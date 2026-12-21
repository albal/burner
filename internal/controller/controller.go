// Package controller is Burner's Stage B controller: it runs one Run from
// kernel command line to final Report.
package controller

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"time"

	"github.com/albal/burner/internal/inventory"
	"github.com/albal/burner/internal/profile"
	"github.com/albal/burner/internal/report"
	"github.com/albal/burner/internal/stressng"
	"github.com/albal/burner/internal/sysroot"
	"github.com/albal/burner/internal/telemetry"
)

// Options is everything the controller takes from its environment besides the
// tools on PATH.
type Options struct {
	Root    sysroot.Root // system-files root; "/" on a real machine
	Log     io.Writer    // human-readable progress
	Console io.Writer    // the machine's screen, for the halt screen
	Retry   RetryPolicy  // Report delivery retries; DefaultRetry on a real machine
}

// Exit codes of Run.
const (
	ExitDelivered   = 0 // the Run reached a Verdict, its final Report was delivered and the end-of-Run action was taken
	ExitError       = 1 // the Run could not start, or the end-of-Run action failed
	ExitUndelivered = 2 // the final Report could not be delivered; the Verdict is on the halt screen and the machine halted
)

// ErrOperatorStop is the cancellation cause of an operator stop (see Run).
var ErrOperatorStop = errors.New("operator stop")

// Run performs one Run and returns the process exit code (see ExitDelivered
// and friends). The end-of-Run action is taken only once the final Report is
// delivered; otherwise the halt screen is shown and the machine halted
// instead.
//
// Cancelling ctx is an operator stop: the running test is killed and the Run
// ends with an ABORT Verdict whose abort_reason is ctx's cancellation cause.
// The final Report is still delivered (with the usual retries) and the
// end-of-Run action still taken.
func Run(ctx context.Context, opts Options) int {
	logf := func(format string, args ...any) { fmt.Fprintf(opts.Log, "burner: "+format+"\n", args...) }

	cmdline, err := opts.Root.Cmdline()
	if err != nil {
		logf("reading kernel command line: %v", err)
		return ExitError
	}
	dest, err := newDestination(opts, cmdline, logf)
	if err != nil {
		logf("%v", err)
		return ExitError
	}

	selector, _ := cmdline.Get("profile")
	p, profileErr := profile.Select(ctx, selector)
	ref := report.ProfileRef{Name: p.Name, Version: p.Version}
	if profileErr != nil {
		// The Run still reports, and ends, under default settings, saying which
		// Profile was asked for.
		ref = report.ProfileRef{Name: cmp.Or(selector, profile.Default)}
		p.Heartbeat = profile.DefaultHeartbeat
		p.EndOfRun = profile.PowerOff
	}
	runID := newRunID()
	machineID := inventory.ReadMachineID(opts.Root)
	start := time.Now()
	envelope := func(kind report.Kind) report.Envelope {
		return report.Envelope{
			SchemaVersion: report.SchemaVersion,
			Kind:          kind,
			RunID:         runID,
			SentAt:        time.Now().UTC(),
			Profile:       ref,
			Machine:       machineID,
			Injected:      p.Inject,
		}
	}
	logf("Run %s with Profile %s, reporting to %s", runID, ref, dest)
	screen := newProgressScreen(opts.Console, runID, ref, start)

	final := report.Final{Envelope: envelope(report.KindFinal), Warnings: []string{}}
	heartbeatSettings := report.HeartbeatSettings{
		IntervalSeconds: p.Heartbeat.Interval.Seconds(),
		Missed:          p.Heartbeat.Missed,
	}
	// A Run whose started Report is lost still runs: its Heartbeats carry the
	// same settings, and its Verdict may yet reach the Collector in the final
	// Report.
	started := report.Started{
		Envelope:  envelope(report.KindStarted),
		Inventory: inventory.Read(opts.Root),
		Heartbeat: heartbeatSettings,
	}
	if err := dest.deliver(ctx, started); err != nil {
		logf("delivering started Report: %v; continuing the Run", err)
		final.Warnings = append(final.Warnings, fmt.Sprintf("started Report was not delivered: %v", err))
	}

	if profileErr != nil {
		logf("%v", profileErr)
		final.Verdict = report.ABORT
		final.AbortReason = profileErr.Error()
	} else {
		run := &runState{root: opts.Root, profile: p, final: &final, logf: logf, screen: screen}
		run.onProgress = func(progress report.Progress, heartbeat bool) {
			tel := telemetry.Read(opts.Root)
			screen.show(progress, tel)
			if !heartbeat {
				return
			}
			hb := report.Heartbeat{
				Envelope:  envelope(report.KindHeartbeat),
				Heartbeat: heartbeatSettings,
				Telemetry: tel,
				Progress:  progress,
			}
			// One attempt: the next Heartbeat supersedes a lost one.
			if err := dest.heartbeat(ctx, hb); err != nil {
				logf("delivering Heartbeat: %v", err)
			}
		}
		if rampUp, ok := run.laptopSafety(attended(p, dest)); ok {
			run.runTests(ctx, rampUp)
		}
	}

	final.Envelope = envelope(report.KindFinal)
	final.ElapsedSeconds = time.Since(start).Seconds()
	if ctx.Err() != nil && final.Verdict != report.ABORT {
		final.Verdict, final.AbortReason = report.ABORT, stopReason(ctx)
	}
	// An operator stop ends the Run, not its delivery or end-of-Run action.
	ctx = context.WithoutCancel(ctx)
	logf("Verdict %s", final.Verdict)
	screen.verdict(final.Verdict, final.AbortReason)
	if err := dest.deliver(ctx, final); err != nil {
		logf("delivering final Report: %v; halting", err)
		showHalt(opts.Console, final.Verdict, runID, dest)
		// Halt, whatever the Profile's end-of-Run action, so the Verdict stays
		// on screen.
		if err := endOfRun(ctx, profile.Halt); err != nil {
			logf("halting: %v", err)
		}
		return ExitUndelivered
	}

	if err := endOfRun(ctx, p.EndOfRun); err != nil {
		logf("end-of-Run action %s: %v", p.EndOfRun, err)
		return ExitError
	}
	return ExitDelivered
}

// attended reports whether someone is likely at the machine to read on-screen
// warnings: the Profile is a technician Profile, or the Run writes its
// Reports to the USB Report partition (a USB or bench Run, no report_url=).
func attended(p profile.Profile, dest destination) bool {
	_, usb := dest.(*usbWriter)
	return p.Technician || usb
}

// destination is where a Run's Reports go: a Collector (report_url=) or the
// USB Report partition.
type destination interface {
	// deliver stores a started or final Report, retrying as the destination
	// allows; an error means it was not delivered.
	deliver(ctx context.Context, msg report.Message) error
	// heartbeat makes one attempt to deliver a Heartbeat.
	heartbeat(ctx context.Context, hb report.Heartbeat) error
	// String describes the destination for the log and the halt screen.
	String() string
}

// newDestination chooses where Reports go: the Collector at report_url= if it
// is given, else the USB Report partition mounted at report_dir= (default
// DefaultReportDir).
func newDestination(opts Options, cmdline sysroot.Cmdline, logf func(string, ...any)) (destination, error) {
	reportURL, _ := cmdline.Get("report_url")
	if reportURL == "" {
		dir, _ := cmdline.Get("report_dir")
		return newUSBWriter(opts.Root, cmp.Or(dir, DefaultReportDir)), nil
	}
	var caPEM []byte
	if caPath, _ := cmdline.Get("report_ca"); caPath != "" {
		var err error
		if caPEM, err = opts.Root.ReadFile(caPath); err != nil {
			return nil, fmt.Errorf("reading report_ca: %w", err)
		}
	}
	return newSender(reportURL, caPEM, opts.Retry, logf)
}

// endOfRun takes the end-of-Run action by running the command of the same name
// (poweroff, reboot or halt) from PATH.
func endOfRun(ctx context.Context, action profile.EndOfRun) error {
	out, err := exec.CommandContext(ctx, string(action)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, bytes.TrimSpace(out))
	}
	return nil
}

// runState is what the steps of one Run share once its Profile is loaded.
type runState struct {
	root    sysroot.Root
	profile profile.Profile
	final   *report.Final // the final Report, filled in as the Run goes
	logf    func(format string, args ...any)
	screen  *progressScreen
	// onProgress is called as each test starts, and with heartbeat true
	// every Heartbeat interval while it runs.
	onProgress func(progress report.Progress, heartbeat bool)
}

// runTests runs the Profile's tests and records their findings and the
// Verdict (see decideVerdict) in the final Report. Heavy workloads ramp up
// through the rampUp instance counts (see runWorkloads). A test that hangs
// ends the Run as ABORT (see testRunner).
//
// While tests run, the machine's temperatures and throttle flags are checked
// every thermal poll interval (see watchThermal): a sensor at the critical
// temperature stops the Run; thermal throttling below it adds a warning.
func (r *runState) runTests(ctx context.Context, rampUp []int) {
	p, final, logf := r.profile, r.final, r.logf
	eccWatch := startECCWatch(r.root, logf)
	// Cancelled, with the reason as its cause, when the Run must stop: an
	// operator stop (ctx) or a critical temperature.
	testsCtx, stopTests := context.WithCancelCause(ctx)
	defer stopTests(nil)
	stopThermal := watchThermal(testsCtx, r.root, p.Thermal, func(c criticalTemperature) {
		logf("%v; stopping the Run", c)
		stopTests(c)
	})
	tests := &testRunner{ctx: testsCtx, onProgress: r.onProgress, interval: p.Heartbeat.Interval.Duration, timeout: p.Heartbeat.Timeout(), logf: logf}
	abort := func(reason string) {
		if final.AbortReason == "" {
			final.AbortReason = reason
		}
	}

	planned := p.CPU.Duration.Duration
	var outcome stressng.Outcome
	err := tests.run(report.CPUVerification, "stress-ng", planned, planned, func(ctx context.Context) (err error) {
		outcome, err = runWorkloads(ctx, p.CPU.Workloads, planned, rampUp)
		return err
	})
	if err == nil && p.Inject {
		// An Injected Run: treat one verification result as a mismatch, so the
		// rest of the Run sees it exactly as it would a real one.
		logf("Injected Run: treating one CPU verification result as a mismatch")
		outcome.Mismatches++
	}
	r.recordFindings("stress-ng", outcome.Mismatches, nil, outcome.Output)
	switch {
	case testsCtx.Err() != nil:
		// Stopped; the reason is recorded by decideVerdict.
	case tests.hung != nil:
		abort("CPU verification " + tests.hung.Error())
	case err != nil:
		logf("%v\n%s", err, outcome.Output)
		abort(fmt.Sprintf("CPU verification did not complete: %v", err))
	}

	if p.RAM != nil && tests.hung == nil && testsCtx.Err() == nil {
		if err := r.verifyRAM(tests, *p.RAM); err != nil {
			logf("%v", err)
			switch {
			case testsCtx.Err() != nil:
			case tests.hung != nil:
				abort("RAM verification " + tests.hung.Error())
			default:
				abort(fmt.Sprintf("RAM verification did not complete: %v", err))
			}
		}
	}

	thermal := stopThermal()
	eccFailed := eccWatch.finish(p.ECC, final)
	stopped := ""
	if testsCtx.Err() != nil {
		stopped = stopReason(testsCtx)
	}
	decideVerdict(final, stopped, tests.hung != nil, eccFailed)
	if w := thermal.warning(p.Thermal); w != "" && final.Verdict != report.ABORT {
		logf("%s", w)
		final.Warnings = append(final.Warnings, w)
	}
}

// recordFindings adds what a verification tool found to the final Report:
// its mismatches and, if no failing address is recorded yet, where it first
// found a fault (nil if it did not say).
func (r *runState) recordFindings(tool string, mismatches int, first *report.FailingAddress, output string) {
	if mismatches == 0 {
		return
	}
	r.logf("%s reported %d verification mismatch(es)\n%s", tool, mismatches, output)
	r.final.Errors.VerificationMismatches += mismatches
	if r.final.FirstFailingAddress == nil {
		r.final.FirstFailingAddress = first
	}
}

// decideVerdict records the Verdict of a Run whose tests have ended, given
// what they found in final: ABORT if they were stopped (stopped is the
// reason: an operator stop or a critical temperature) or a tool hung, else
// FAIL if any test found a fault (verification mismatches, or eccFailed),
// else ABORT if any test could not complete (final.AbortReason says why),
// else PASS.
func decideVerdict(final *report.Final, stopped string, hung, eccFailed bool) {
	switch {
	case stopped != "":
		final.Verdict = report.ABORT
		final.AbortReason = stopped
	case hung:
		// The Collector has already timed the Run out: it stays ABORT.
		final.Verdict = report.ABORT
	case final.Errors.VerificationMismatches > 0, eccFailed:
		final.Verdict = report.FAIL
		final.AbortReason = ""
	case final.AbortReason != "":
		final.Verdict = report.ABORT
	default:
		final.Verdict = report.PASS
	}
}

// stopReason is the abort_reason of a Run whose tests were stopped by
// cancelling ctx: a critical temperature, or else an operator stop.
func stopReason(ctx context.Context) string {
	cause := context.Cause(ctx)
	var critical criticalTemperature
	if errors.As(cause, &critical) || errors.Is(cause, ErrOperatorStop) {
		return cause.Error()
	}
	return fmt.Sprintf("%v: %v", ErrOperatorStop, cause)
}

// workloadStressors maps each Profile workload to its stress-ng stressors.
var workloadStressors = map[profile.Workload]stressng.Stressors{
	profile.Integer: stressng.Integer,
	profile.Cache:   stressng.Cache,
	profile.FPSIMD:  stressng.FPSIMD,
	profile.Mixed:   stressng.Mixed,
}

// runWorkloads runs the workloads one after another, sharing the duration
// equally, and adds up their mismatches. It stops at the first workload that
// cannot complete.
//
// A heavy workload with rampUp steps runs once at each step's instance count
// and then at full load, its share of the duration split equally between
// them.
func runWorkloads(ctx context.Context, workloads []profile.Workload, duration time.Duration, rampUp []int) (stressng.Outcome, error) {
	var total stressng.Outcome
	share := duration / time.Duration(len(workloads))
	for _, w := range workloads {
		runs := []stressng.CPU{{Stressors: workloadStressors[w], Timeout: share}}
		if heavyWorkloads[w] && len(rampUp) > 0 {
			step := share / time.Duration(len(rampUp)+1)
			runs = runs[:0]
			for _, n := range rampUp {
				runs = append(runs, stressng.CPU{Stressors: workloadStressors[w].WithInstances(n), Timeout: step})
			}
			runs = append(runs, stressng.CPU{Stressors: workloadStressors[w], Timeout: step})
		}
		for _, run := range runs {
			o, err := stressng.RunCPU(ctx, run)
			total.Mismatches += o.Mismatches
			total.Output += o.Output
			if err != nil {
				return total, fmt.Errorf("%s workload: %w", w, err)
			}
		}
	}
	return total, nil
}

// testRunner runs a Run's test tools one at a time, reporting progress as
// each starts and sending a Heartbeat every interval while it runs.
//
// A tool still running its limit plus the missed-Heartbeat timeout after it
// started is hung: Heartbeats stop, so the Collector times the Run out even if
// the tool cannot be killed, and the tool is killed. No further tool runs.
type testRunner struct {
	ctx        context.Context
	onProgress func(progress report.Progress, heartbeat bool)
	interval   time.Duration // between Heartbeats
	timeout    time.Duration // the Profile's missed-Heartbeat timeout
	logf       func(string, ...any)
	// hung says which tool hung, once one has.
	hung error
}

// run runs one tool as the given test. planned is how long the tool should
// take (0 if unknown), reported in each Heartbeat; limit is how long it may
// take before the hang timeout starts. It returns the tool's error.
func (r *testRunner) run(test report.TestName, tool string, planned, limit time.Duration, fn func(context.Context) error) error {
	limit += r.timeout
	toolCtx, cancel := context.WithTimeout(r.ctx, limit)
	defer cancel()
	start := time.Now()
	progress := func() report.Progress {
		return report.Progress{Test: test, ElapsedSeconds: time.Since(start).Seconds(), PlannedSeconds: planned.Seconds()}
	}
	r.onProgress(progress(), false)
	stop := startHeartbeats(toolCtx, r.interval, func() { r.onProgress(progress(), true) })
	err := fn(toolCtx)
	stop()
	if err != nil && r.ctx.Err() == nil && toolCtx.Err() != nil {
		r.hung = fmt.Errorf("hung: %s still running %v after starting (planned %v)", tool, limit, planned)
		r.logf("%v; killed", r.hung)
	}
	return err
}

// startHeartbeats calls beat every interval until ctx is done or the returned
// stop function is called; stop waits for a Heartbeat in flight, so no
// Heartbeat follows it.
func startHeartbeats(ctx context.Context, interval time.Duration, beat func()) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				beat()
			}
		}
	}()
	return func() { cancel(); <-done }
}

// newRunID returns a random (version 4) UUID.
func newRunID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
