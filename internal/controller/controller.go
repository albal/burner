// Package controller is Burner's Stage B controller: it runs one Run from
// kernel command line to final Report.
package controller

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"time"

	"github.com/albal/burner/internal/inventory"
	"github.com/albal/burner/internal/report"
	"github.com/albal/burner/internal/stressng"
	"github.com/albal/burner/internal/sysroot"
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
	ExitDelivered   = 0 // the Run reached a Verdict and its final Report was delivered
	ExitError       = 1 // the Run could not start
	ExitUndelivered = 2 // the final Report could not be delivered; the Verdict is on the halt screen
)

// profile is the hard-coded minimal Profile until Profiles are loaded from
// TOML.
type profile struct {
	report.ProfileRef
	CPU stressng.CPU
}

var minimalProfile = profile{
	ProfileRef: report.ProfileRef{Name: "minimal", Version: "0"},
	CPU:        stressng.CPU{Timeout: 60 * time.Second},
}

// Run performs one Run and returns the process exit code (see ExitDelivered
// and friends).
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

	p := minimalProfile
	runID := newRunID()
	machineID := inventory.ReadMachineID(cfg.Root)
	start := time.Now()
	envelope := func(kind report.Kind) report.Envelope {
		return report.Envelope{
			SchemaVersion: report.SchemaVersion,
			Kind:          kind,
			RunID:         runID,
			SentAt:        time.Now().UTC(),
			Profile:       p.ProfileRef,
			Machine:       machineID,
		}
	}
	logf("Run %s with Profile %s v%s, reporting to %s", runID, p.Name, p.Version, reportURL)

	final := report.Final{Envelope: envelope(report.KindFinal), Warnings: []string{}}
	// A Run whose started Report is lost still runs: its Verdict may yet reach
	// the Collector in the final Report.
	started := report.Started{
		Envelope:  envelope(report.KindStarted),
		Inventory: inventory.Read(cfg.Root),
	}
	if err := sender.deliver(ctx, report.KindStarted, started); err != nil {
		logf("delivering started Report: %v; continuing the Run", err)
		final.Warnings = append(final.Warnings, fmt.Sprintf("started Report was not delivered: %v", err))
	}

	outcome, err := stressng.RunCPU(ctx, p.CPU)
	switch {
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
	if err := sender.deliver(ctx, report.KindFinal, final); err != nil {
		logf("delivering final Report: %v; halting", err)
		showHalt(cfg.Console, final.Verdict, runID, reportURL)
		return ExitUndelivered
	}
	return ExitDelivered
}

// newRunID returns a random (version 4) UUID.
func newRunID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
