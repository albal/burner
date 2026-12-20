// Package controller is Burner's Stage B controller: it runs one Run from
// kernel command line to final Report.
package controller

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"time"

	"github.com/albal/burner/internal/report"
	"github.com/albal/burner/internal/stressng"
	"github.com/albal/burner/internal/sysroot"
	"github.com/albal/burner/internal/telemetry"
)

// Config is everything the controller takes from its environment besides the
// tools on PATH.
type Config struct {
	Root sysroot.Root // system-files root; "/" on a real machine
	Log  io.Writer    // human-readable progress

	// Overrides of the Profile's settings, for tests; zero keeps the
	// Profile's value. (Profiles will carry these settings.)
	HeartbeatInterval time.Duration
	HeartbeatTimeout  time.Duration // default: 3 missed Heartbeats
	CPUDuration       time.Duration
}

// missedHeartbeats is how many Heartbeats a Run may miss before the
// Collector gives it an ABORT Verdict.
const missedHeartbeats = 3

// profile is the hard-coded minimal Profile until Profiles are loaded from
// TOML.
type profile struct {
	report.ProfileRef
	CPU               stressng.CPU
	HeartbeatInterval time.Duration
	HeartbeatTimeout  time.Duration
}

var minimalProfile = profile{
	ProfileRef:        report.ProfileRef{Name: "minimal", Version: "0"},
	CPU:               stressng.CPU{Timeout: 60 * time.Second},
	HeartbeatInterval: 30 * time.Second,
}

// withOverrides applies cfg's test overrides to p.
func (p profile) withOverrides(cfg Config) profile {
	if cfg.HeartbeatInterval > 0 {
		p.HeartbeatInterval = cfg.HeartbeatInterval
	}
	if cfg.HeartbeatTimeout > 0 {
		p.HeartbeatTimeout = cfg.HeartbeatTimeout
	}
	if p.HeartbeatTimeout == 0 {
		p.HeartbeatTimeout = missedHeartbeats * p.HeartbeatInterval
	}
	if cfg.CPUDuration > 0 {
		p.CPU.Timeout = cfg.CPUDuration
	}
	return p
}

// Run performs one Run and returns the process exit code: 0 when the Run
// reached a Verdict and its Reports were delivered, non-zero otherwise.
func Run(ctx context.Context, cfg Config) int {
	logf := func(format string, args ...any) { fmt.Fprintf(cfg.Log, "burner: "+format+"\n", args...) }

	cmdline, err := cfg.Root.Cmdline()
	if err != nil {
		logf("reading kernel command line: %v", err)
		return 1
	}
	reportURL, _ := cmdline.Get("report_url")
	if reportURL == "" {
		logf("no report_url= on the kernel command line")
		return 1
	}
	sender := &sender{baseURL: reportURL}

	p := minimalProfile.withOverrides(cfg)
	runID := newRunID()
	start := time.Now()
	envelope := func(kind report.Kind) report.Envelope {
		return report.Envelope{
			SchemaVersion: report.SchemaVersion,
			Kind:          kind,
			RunID:         runID,
			SentAt:        time.Now().UTC(),
			Profile:       p.ProfileRef,
		}
	}
	logf("Run %s with Profile %s v%s, reporting to %s", runID, p.Name, p.Version, reportURL)

	started := report.Started{
		Envelope: envelope(report.KindStarted),
		Heartbeat: report.HeartbeatSettings{
			IntervalSeconds: p.HeartbeatInterval.Seconds(),
			TimeoutSeconds:  p.HeartbeatTimeout.Seconds(),
		},
	}
	if err := sender.send(ctx, started); err != nil {
		logf("delivering started Report: %v", err)
		return 1
	}

	final := report.Final{Envelope: envelope(report.KindFinal), Warnings: []string{}}
	// A tool that overruns its planned duration by the missed-Heartbeat
	// timeout is hung: Heartbeats stop (so the Collector times the Run out
	// even if the tool cannot be killed) and the tool is killed.
	toolLimit := p.CPU.Timeout + p.HeartbeatTimeout
	toolCtx, cancelTool := context.WithTimeout(ctx, toolLimit)
	defer cancelTool()
	stopHeartbeats := startHeartbeats(toolCtx, p.HeartbeatInterval, func() {
		hb := report.Heartbeat{
			Envelope:  envelope(report.KindHeartbeat),
			Telemetry: telemetry.Read(cfg.Root),
			Progress: report.Progress{
				Test:           "cpu",
				ElapsedSeconds: time.Since(start).Seconds(),
				PlannedSeconds: p.CPU.Timeout.Seconds(),
			},
		}
		if err := sender.send(ctx, hb); err != nil {
			logf("delivering Heartbeat: %v", err)
		}
	})
	outcome, err := stressng.RunCPU(toolCtx, p.CPU)
	stopHeartbeats()
	switch {
	case err != nil && ctx.Err() == nil && toolCtx.Err() != nil:
		logf("stress-ng hung: still running %v after its planned %v; killed\n%s", toolLimit, p.CPU.Timeout, outcome.Output)
		final.Verdict = report.ABORT
		final.Warnings = append(final.Warnings, fmt.Sprintf("CPU verification hung: stress-ng still running %v after its planned %v", toolLimit, p.CPU.Timeout))
	case err != nil:
		logf("%v\n%s", err, outcome.Output)
		final.Verdict = report.ABORT
		final.Warnings = append(final.Warnings, fmt.Sprintf("CPU verification did not complete: %v", err))
	case outcome.Mismatches > 0:
		logf("stress-ng reported %d verification mismatch(es)\n%s", outcome.Mismatches, outcome.Output)
		final.Verdict = report.FAIL
		final.Errors.VerificationMismatches = outcome.Mismatches
	default:
		final.Verdict = report.PASS
	}

	final.Envelope = envelope(report.KindFinal)
	final.ElapsedSeconds = time.Since(start).Seconds()
	logf("Verdict %s", final.Verdict)
	if err := sender.send(ctx, final); err != nil {
		logf("delivering final Report: %v", err)
		return 1
	}
	return 0
}

// newRunID returns a random (version 4) UUID.
func newRunID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// startHeartbeats calls beat every interval until the returned stop function
// is called; stop waits for a Heartbeat in flight, so no Heartbeat follows it.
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
