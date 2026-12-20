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
	reportURL, _ := cmdline.Get("report_url")
	if reportURL == "" {
		logf("no report_url= on the kernel command line")
		return ExitError
	}
	var caPEM []byte
	if caPath, _ := cmdline.Get("report_ca"); caPath != "" {
		if caPEM, err = cfg.Root.ReadFile(caPath); err != nil {
			logf("reading report_ca: %v", err)
			return ExitError
		}
	}
	sender, err := newSender(reportURL, caPEM, cfg.Retry, logf)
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
	logf("Run %s with Profile %s v%s, reporting to %s", runID, ref.Name, ref.Version, reportURL)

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
	if err := sender.deliver(ctx, report.KindStarted, started); err != nil {
		logf("delivering started Report: %v; continuing the Run", err)
		final.Warnings = append(final.Warnings, fmt.Sprintf("started Report was not delivered: %v", err))
	}

	if profileErr != nil {
		logf("%v", profileErr)
		final.Verdict = report.ABORT
		final.AbortReason = profileErr.Error()
	} else {
		heartbeat := func(progress report.Progress) {
			hb := report.Heartbeat{
				Envelope:  envelope(report.KindHeartbeat),
				Telemetry: telemetry.Read(cfg.Root),
				Progress:  progress,
			}
			// One attempt: the next Heartbeat supersedes a lost one.
			if err := sender.send(ctx, hb); err != nil {
				logf("delivering Heartbeat: %v", err)
			}
		}
		runTests(ctx, cfg.Root, p, &final, heartbeat, logf)
	}

	final.Envelope = envelope(report.KindFinal)
	final.ElapsedSeconds = time.Since(start).Seconds()
	if ctx.Err() != nil && final.Verdict != report.ABORT {
		final.Verdict, final.AbortReason = report.ABORT, operatorStopReason(ctx)
	}
	// An operator stop ends the Run, not its delivery or end-of-Run action.
	ctx = context.WithoutCancel(ctx)
	logf("Verdict %s", final.Verdict)
	if err := sender.deliver(ctx, report.KindFinal, final); err != nil {
		logf("delivering final Report: %v; halting", err)
		showHalt(cfg.Console, final.Verdict, runID, reportURL)
		return ExitUndelivered
	}

	if err := endOfRun(ctx, p.EndOfRun); err != nil {
		logf("end-of-Run action %s: %v", p.EndOfRun, err)
		return ExitError
	}
	return ExitDelivered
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

// runTests runs the Profile's tests and records the Verdict in final. While a
// test runs, heartbeat is called every Heartbeat interval, and the machine's
// temperatures are checked every thermal poll interval: a sensor at the
// critical temperature stops the test and the Run is ABORT.
//
// A test still running its planned duration plus the missed-Heartbeat timeout
// is hung: Heartbeats stop, so the Collector times the Run out even if the
// tool cannot be killed, and the tool is killed.
func runTests(ctx context.Context, root sysroot.Root, p profile.Profile, final *report.Final, heartbeat func(report.Progress), logf func(string, ...any)) {
	planned := p.CPU.Duration.Duration
	limit := planned + p.Heartbeat.Timeout()
	toolCtx, cancelTool := context.WithTimeout(ctx, limit)
	defer cancelTool()
	start := time.Now()
	stopHeartbeats := startHeartbeats(toolCtx, p.Heartbeat.Interval.Duration, func() {
		heartbeat(report.Progress{Test: "cpu", ElapsedSeconds: time.Since(start).Seconds(), PlannedSeconds: planned.Seconds()})
	})
	var critical *criticalTemperature
	stopThermal := watchThermal(toolCtx, root, p.Thermal, func(c criticalTemperature) {
		critical = &c
		cancelTool()
	})
	outcome, err := runWorkloads(toolCtx, p.CPU.Workloads, planned)
	thermal := stopThermal()
	stopHeartbeats()
	if critical != nil {
		logf("%v; stopped the CPU stage\n%s", critical, outcome.Output)
		final.Verdict = report.ABORT
		final.AbortReason = critical.Error()
		return
	}
	if err == nil && p.Inject {
		// An Injected Run: treat one verification result as a mismatch, so the
		// rest of the Run sees it exactly as it would a real one.
		logf("Injected Run: treating one CPU verification result as a mismatch")
		outcome.Mismatches++
	}
	switch {
	case ctx.Err() != nil:
		logf("%s; stopped the CPU stage\n%s", operatorStopReason(ctx), outcome.Output)
		final.Verdict = report.ABORT
		final.AbortReason = operatorStopReason(ctx)
		return
	case err != nil && toolCtx.Err() != nil:
		logf("stress-ng hung: still running %v after starting (planned %v); killed\n%s", limit, planned, outcome.Output)
		final.Verdict = report.ABORT
		final.AbortReason = fmt.Sprintf("CPU verification hung: stress-ng still running %v after starting (planned %v)", limit, planned)
	case err != nil:
		logf("%v\n%s", err, outcome.Output)
		final.Verdict = report.ABORT
		final.AbortReason = fmt.Sprintf("CPU verification did not complete: %v", err)
	case outcome.Mismatches > 0:
		logf("stress-ng reported %d verification mismatch(es)\n%s", outcome.Mismatches, outcome.Output)
		final.Verdict = report.FAIL
		final.Errors.VerificationMismatches = outcome.Mismatches
	default:
		final.Verdict = report.PASS
	}
	if w := thermal.warning(p.Thermal); w != "" && final.Verdict != report.ABORT {
		logf("%s", w)
		final.Warnings = append(final.Warnings, w)
	}
}

// operatorStopReason is the abort_reason of a Run stopped by cancelling ctx.
func operatorStopReason(ctx context.Context) string {
	cause := context.Cause(ctx)
	if errors.Is(cause, ErrOperatorStop) {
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
func runWorkloads(ctx context.Context, workloads []profile.Workload, duration time.Duration) (stressng.Outcome, error) {
	var total stressng.Outcome
	share := duration / time.Duration(len(workloads))
	for _, w := range workloads {
		o, err := stressng.RunCPU(ctx, stressng.CPU{Stressors: workloadStressors[w], Timeout: share})
		total.Mismatches += o.Mismatches
		total.Output += o.Output
		if err != nil {
			return total, fmt.Errorf("%s workload: %w", w, err)
		}
	}
	return total, nil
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
