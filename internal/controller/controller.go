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
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/albal/burner/internal/inventory"
	"github.com/albal/burner/internal/profile"
	"github.com/albal/burner/internal/report"
	"github.com/albal/burner/internal/stressng"
	"github.com/albal/burner/internal/sysroot"
	"github.com/albal/burner/internal/telemetry"
)

// Config is everything the controller takes from its environment besides the
// tools on PATH.
type Config struct {
	Root    sysroot.Root // system-files root; "/" on a real machine
	Log     io.Writer    // human-readable progress
	Console io.Writer    // the machine's screen, for the halt screen
	Retry   RetryPolicy  // Report delivery retries; DefaultRetry on a real machine
}

// Exit codes of Run.
const (
	ExitDelivered   = 0 // the Run reached a Verdict, its final Report was delivered and the end-of-Run action was taken
	ExitError       = 1 // the Run could not start, or the end-of-Run action failed
	ExitUndelivered = 2 // the final Report could not be delivered; the Verdict is on the halt screen
)

// ErrOperatorStop is the cancellation cause of an operator stop (see Run).
var ErrOperatorStop = errors.New("operator stop")

// Run performs one Run and returns the process exit code (see ExitDelivered
// and friends). The end-of-Run action is taken only once the final Report is
// delivered; otherwise the halt screen is shown instead.
//
// Cancelling ctx is an operator stop: the running test is killed and the Run
// ends with an ABORT Verdict whose abort_reason is ctx's cancellation cause.
// The final Report is still delivered (with the usual retries) and the
// end-of-Run action still taken.
func Run(ctx context.Context, cfg Config) int {
	logf := func(format string, args ...any) { fmt.Fprintf(cfg.Log, "burner: "+format+"\n", args...) }

	cmdline, err := cfg.Root.Cmdline()
	if err != nil {
		logf("reading kernel command line: %v", err)
		return ExitError
	}
	dest, err := newDestination(cfg, cmdline, logf)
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
	machineID := inventory.ReadMachineID(cfg.Root)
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
	logf("Run %s with Profile %s v%s, reporting to %s", runID, ref.Name, ref.Version, dest)
	screen := newProgressScreen(cfg.Console, runID, ref, start)

	final := report.Final{Envelope: envelope(report.KindFinal), Warnings: []string{}}
	// A Run whose started Report is lost still runs: its Verdict may yet reach
	// the Collector in the final Report.
	started := report.Started{
		Envelope:  envelope(report.KindStarted),
		Inventory: inventory.Read(cfg.Root),
		Heartbeat: report.HeartbeatSettings{
			IntervalSeconds: p.Heartbeat.Interval.Seconds(),
			Missed:          p.Heartbeat.Missed,
		},
	}
	if err := dest.deliver(ctx, report.KindStarted, started); err != nil {
		logf("delivering started Report: %v; continuing the Run", err)
		final.Warnings = append(final.Warnings, fmt.Sprintf("started Report was not delivered: %v", err))
	}

	if profileErr != nil {
		logf("%v", profileErr)
		final.Verdict = report.ABORT
		final.AbortReason = profileErr.Error()
	} else {
		onProgress := func(progress report.Progress, heartbeat bool) {
			tel := telemetry.Read(cfg.Root)
			screen.show(progress, tel)
			if !heartbeat {
				return
			}
			hb := report.Heartbeat{
				Envelope:  envelope(report.KindHeartbeat),
				Telemetry: tel,
				Progress:  progress,
			}
			// One attempt: the next Heartbeat supersedes a lost one.
			if err := dest.heartbeat(ctx, hb); err != nil {
				logf("delivering Heartbeat: %v", err)
			}
		}
		runTests(ctx, cfg.Root, p, &final, onProgress, logf)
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
	if err := dest.deliver(ctx, report.KindFinal, final); err != nil {
		logf("delivering final Report: %v; halting", err)
		showHalt(cfg.Console, final.Verdict, runID, dest)
		return ExitUndelivered
	}

	if err := endOfRun(ctx, p.EndOfRun); err != nil {
		logf("end-of-Run action %s: %v", p.EndOfRun, err)
		return ExitError
	}
	return ExitDelivered
}

// destination is where a Run's Reports go: a Collector (report_url=) or the
// USB Report partition.
type destination interface {
	// deliver stores a started or final Report, retrying as the destination
	// allows; an error means it was not delivered.
	deliver(ctx context.Context, kind report.Kind, msg any) error
	// heartbeat makes one attempt to deliver a Heartbeat.
	heartbeat(ctx context.Context, hb report.Heartbeat) error
	// String describes the destination for the log and the halt screen.
	String() string
}

// newDestination chooses where Reports go: the Collector at report_url= if it
// is given, else the USB Report partition mounted at report_dir= (default
// DefaultReportDir).
func newDestination(cfg Config, cmdline sysroot.Cmdline, logf func(string, ...any)) (destination, error) {
	reportURL, _ := cmdline.Get("report_url")
	if reportURL == "" {
		dir, _ := cmdline.Get("report_dir")
		return newUSBWriter(cfg.Root, cmp.Or(dir, DefaultReportDir)), nil
	}
	var caPEM []byte
	if caPath, _ := cmdline.Get("report_ca"); caPath != "" {
		var err error
		if caPEM, err = cfg.Root.ReadFile(caPath); err != nil {
			return nil, fmt.Errorf("reading report_ca: %w", err)
		}
	}
	return newSender(reportURL, caPEM, cfg.Retry, logf)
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

// runTests runs the Profile's tests and records the Verdict in final: ABORT
// if the Run was stopped (operator stop, critical temperature, a hung tool),
// else FAIL if any test found a fault, else ABORT if any test could not
// complete, else PASS. It calls onProgress as each test starts, and with
// heartbeat true every Heartbeat interval while it runs. A test that hangs
// ends the Run as ABORT (see testRunner).
//
// While tests run, the machine's temperatures and throttle flags are checked
// every thermal poll interval (see watchThermal): a sensor at the critical
// temperature stops the Run; thermal throttling below it adds a warning.
func runTests(ctx context.Context, root sysroot.Root, p profile.Profile, final *report.Final, onProgress func(progress report.Progress, heartbeat bool), logf func(string, ...any)) {
	var rampUp []int
	if by := inventory.DetectLaptop(root); len(by) > 0 {
		rule := p.Laptop.HeavyWorkloads
		logf("laptop (%s): heavy workloads rule %s", strings.Join(by, ", "), rule)
		final.LaptopSafety = &report.LaptopSafety{DetectedBy: by, HeavyWorkloads: string(rule)}
		switch heavy := slices.ContainsFunc(p.CPU.Workloads, func(w profile.Workload) bool { return heavyWorkloads[w] }); {
		case rule == profile.AbortOnLaptop && heavy:
			final.Verdict = report.ABORT
			final.AbortReason = fmt.Sprintf("laptop (%s): the Profile does not run heavy workloads on laptops", strings.Join(by, ", "))
			logf("%s", final.AbortReason)
			return
		case rule == profile.RampUp && heavy:
			rampUp = rampUpSteps(root)
			final.LaptopSafety.RampUpInstances = rampUp
		}
	}

	eccWatch := startECCWatch(root, logf)
	// Cancelled, with the reason as its cause, when the Run must stop: an
	// operator stop (ctx) or a critical temperature.
	testsCtx, stopTests := context.WithCancelCause(ctx)
	defer stopTests(nil)
	stopThermal := watchThermal(testsCtx, root, p.Thermal, func(c criticalTemperature) {
		logf("%v; stopping the Run", c)
		stopTests(c)
	})
	tests := &testRunner{ctx: testsCtx, onProgress: onProgress, interval: p.Heartbeat.Interval.Duration, timeout: p.Heartbeat.Timeout(), logf: logf}
	abort := func(reason string) {
		if final.AbortReason == "" {
			final.AbortReason = reason
		}
	}

	planned := p.CPU.Duration.Duration
	var outcome stressng.Outcome
	err := tests.run("cpu", "stress-ng", planned, planned, func(ctx context.Context) (err error) {
		outcome, err = runWorkloads(ctx, p.CPU.Workloads, planned, rampUp)
		return err
	})
	if err == nil && p.Inject {
		// An Injected Run: treat one verification result as a mismatch, so the
		// rest of the Run sees it exactly as it would a real one.
		logf("Injected Run: treating one CPU verification result as a mismatch")
		outcome.Mismatches++
	}
	if outcome.Mismatches > 0 {
		logf("stress-ng reported %d verification mismatch(es)\n%s", outcome.Mismatches, outcome.Output)
		final.Errors.VerificationMismatches += outcome.Mismatches
	}
	switch {
	case testsCtx.Err() != nil:
		// Stopped; the reason is recorded below.
	case tests.hung != nil:
		abort("CPU verification " + tests.hung.Error())
	case err != nil:
		logf("%v\n%s", err, outcome.Output)
		abort(fmt.Sprintf("CPU verification did not complete: %v", err))
	}

	if p.RAM != nil && tests.hung == nil && testsCtx.Err() == nil {
		if err := verifyRAM(tests, root, *p.RAM, final); err != nil {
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

	switch {
	case testsCtx.Err() != nil:
		final.Verdict = report.ABORT
		final.AbortReason = stopReason(testsCtx)
	case tests.hung != nil:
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
	if w := thermal.warning(p.Thermal); w != "" && final.Verdict != report.ABORT {
		logf("%s", w)
		final.Warnings = append(final.Warnings, w)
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

// heavyWorkloads are the workloads that draw the most power and heat (AVX
// and wider SIMD): on a laptop they ramp up in steps.
var heavyWorkloads = map[profile.Workload]bool{profile.FPSIMD: true}

// rampUpPercents are the steps of a stepped ramp-up, as shares of the online
// CPUs loaded, before full load.
var rampUpPercents = []int{25, 50, 75}

// rampUpSteps returns the instance counts of a stepped ramp-up on this
// machine: rampUpPercents of its online CPUs, at least one each.
func rampUpSteps(root sysroot.Root) []int {
	cpus := cmp.Or(inventory.OnlineCPUs(root), runtime.NumCPU())
	steps := make([]int, len(rampUpPercents))
	for i, pct := range rampUpPercents {
		steps[i] = max(1, (cpus*pct+99)/100)
	}
	return steps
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
func (r *testRunner) run(test, tool string, planned, limit time.Duration, fn func(context.Context) error) error {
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
