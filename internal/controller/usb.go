package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/albal/burner/internal/report"
	"github.com/albal/burner/internal/sysroot"
)

// DefaultReportDir is the machine path where the USB Report partition is
// mounted when the kernel command line has no report_dir=.
const DefaultReportDir = "/mnt/burner-reports"

// usbWriter writes Reports to the USB Report partition, laid out as the
// reference Collector stores them: <dir>/<run-id>/<seq>-<kind>.json, plus a
// human-readable summary.txt once the final Report is written. Heartbeats are
// not written: nothing watches the partition during a Run.
type usbWriter struct {
	machinePath string // as given on the kernel command line, for messages
	dir         string // the same directory under the system-files root
}

// newUSBWriter returns a usbWriter for the partition mounted at machinePath.
// A partition that is missing (e.g. booted from CD-ROM) fails each delivery,
// so the Run still runs and ends on the halt screen showing its Verdict.
func newUSBWriter(root sysroot.Root, machinePath string) *usbWriter {
	return &usbWriter{machinePath: machinePath, dir: filepath.Join(string(root), filepath.FromSlash(machinePath))}
}

func (u *usbWriter) String() string { return "the USB Report partition at " + u.machinePath }

func (u *usbWriter) heartbeat(context.Context, report.Heartbeat) error { return nil }

func (u *usbWriter) deliver(_ context.Context, kind report.Kind, msg any) error {
	body, err := json.MarshalIndent(msg, "", "  ")
	if err != nil {
		return err
	}
	if fi, err := os.Stat(u.dir); err != nil || !fi.IsDir() {
		return fmt.Errorf("no USB Report partition mounted at %s", u.machinePath)
	}
	runDir := filepath.Join(u.dir, runIDOf(msg))
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return err
	}
	existing, err := filepath.Glob(filepath.Join(runDir, "*.json"))
	if err != nil {
		return err
	}
	if err := writeFileSync(runDir, fmt.Sprintf("%04d-%s.json", len(existing)+1, kind), append(body, '\n')); err != nil {
		return err
	}
	if final, ok := msg.(report.Final); ok {
		return writeFileSync(runDir, "summary.txt", []byte(summary(final)))
	}
	return nil
}

func runIDOf(msg any) string {
	switch m := msg.(type) {
	case report.Started:
		return m.RunID
	case report.Final:
		return m.RunID
	case report.Heartbeat:
		return m.RunID
	}
	panic(fmt.Sprintf("not a Report message: %T", msg))
}

// writeFileSync writes name in dir atomically and durably: the stick may be
// pulled as soon as the machine powers off.
func writeFileSync(dir, name string, data []byte) error {
	tmp := filepath.Join(dir, "."+name+".tmp")
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil {
		d.Sync() // best effort: FAT has no directory fsync on some kernels
		d.Close()
	}
	return nil
}

// summary is the human-readable form of a final Report.
func summary(f report.Final) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Burner Run summary\n\n")
	fmt.Fprintf(&b, "Verdict:  %s\n", f.Verdict)
	if f.AbortReason != "" {
		fmt.Fprintf(&b, "Reason:   %s\n", f.AbortReason)
	}
	fmt.Fprintf(&b, "Run ID:   %s\n", f.RunID)
	fmt.Fprintf(&b, "Profile:  %s %s\n", f.Profile.Name, cmpVersion(f.Profile.Version))
	fmt.Fprintf(&b, "Machine:  system UUID %s, serial %s\n", orUnknown(f.Machine.SystemUUID), orUnknown(f.Machine.Serial))
	fmt.Fprintf(&b, "Finished: %s\n", f.SentAt.Format("2006-01-02 15:04:05 MST"))
	fmt.Fprintf(&b, "Elapsed:  %s\n", formatElapsed(f.ElapsedSeconds))
	if f.Injected {
		fmt.Fprintf(&b, "Injected: yes (test-only Run: its Profile deliberately corrupted a verification result)\n")
	}
	fmt.Fprintf(&b, "\nErrors\n  verification mismatches: %d\n", f.Errors.VerificationMismatches)
	fmt.Fprintf(&b, "ECC:      %s\n", eccSummary(f.ECC))
	if a := f.FirstFailingAddress; a != nil {
		fmt.Fprintf(&b, "First failing address: %s\n", addressSummary(*a))
	}
	if l := f.LaptopSafety; l != nil {
		fmt.Fprintf(&b, "Laptop safety: laptop (%s), heavy workloads %s", strings.Join(l.DetectedBy, ", "), l.HeavyWorkloads)
		if len(l.RampUpInstances) > 0 {
			steps := make([]string, len(l.RampUpInstances))
			for i, n := range l.RampUpInstances {
				steps[i] = strconv.Itoa(n)
			}
			fmt.Fprintf(&b, ", ramp-up instances %s", strings.Join(steps, ", "))
		}
		b.WriteString("\n")
	}
	if len(f.Warnings) > 0 {
		fmt.Fprintf(&b, "\nWarnings\n")
		for _, w := range f.Warnings {
			fmt.Fprintf(&b, "  - %s\n", w)
		}
	}
	return b.String()
}

// eccSummary describes the Run's ECC error counts in one line.
func eccSummary(e *report.ECC) string {
	switch {
	case e == nil:
		return "not read"
	case !e.Exposed || e.ECCCounts == nil:
		return "not exposed"
	}
	c := e.ECCCounts
	return fmt.Sprintf("%d corrected (threshold %d), %d uncorrected during the Run; %d corrected, %d uncorrected before it",
		c.Corrected, c.CorrectedThreshold, c.Uncorrected, c.CorrectedBeforeRun, c.UncorrectedBeforeRun)
}

// addressSummary describes where a RAM tool first found a fault, in each form
// the tool gave.
func addressSummary(a report.FailingAddress) string {
	parts := []string{a.Tool}
	for _, form := range []struct{ name, value string }{
		{"physical", a.PhysicalAddress},
		{"virtual", a.VirtualAddress},
		{"buffer offset", a.BufferOffset},
	} {
		if form.value != "" {
			parts = append(parts, form.name+" "+form.value)
		}
	}
	return strings.Join(parts, ", ")
}

func cmpVersion(v string) string {
	if v == "" {
		return "(no version)"
	}
	return "v" + v
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}
