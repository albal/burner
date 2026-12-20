package testpoint

import (
	"strings"
	"testing"
)

func TestWithoutReportURLReportsGoToTheUSBReportPartition(t *testing.T) {
	machine := NewMachine(t)
	partition := machine.MountReportPartition(DefaultReportPartition)
	machine.SetCmdline("BOOT_IMAGE=/vmlinuz profile=quick")
	machine.InstallTool("stress-ng", StandInStressNGMismatch())

	res := machine.RunController(runTimeout)

	if res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	reports := partition.OnlyRun(t)
	assertKinds(t, reports, "started", "final")
	final := reports[1]
	if final.Verdict != "FAIL" {
		t.Errorf("final Verdict %q, want FAIL", final.Verdict)
	}
	assertProfile(t, final, "quick", "4")
	summary := partition.Summary(t, final.RunID)
	// quick runs stress-ng once per CPU workload; the stand-in reports one
	// mismatch each time.
	for _, want := range []string{"FAIL", final.RunID, "quick", "verification mismatches: 4"} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary does not mention %q:\n%s", want, summary)
		}
	}
	if got := machine.EndOfRunActions(); len(got) != 1 || got[0] != "poweroff" {
		t.Errorf("end-of-Run actions %v, want [poweroff]", got)
	}
}

func TestReportDirParameterNamesWhereTheReportPartitionIsMounted(t *testing.T) {
	machine := NewMachine(t)
	partition := machine.MountReportPartition("/media/usb-reports")
	machine.SetCmdline("profile=quick report_dir=/media/usb-reports")
	machine.InstallTool("stress-ng", StandInStressNGPass())

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	reports := partition.OnlyRun(t)
	assertKinds(t, reports, "started", "final")
	if got := reports[1].Verdict; got != "PASS" {
		t.Errorf("final Verdict %q, want PASS", got)
	}
}

func TestWithNoReportPartitionTheRunHaltsShowingItsVerdict(t *testing.T) {
	machine := NewMachine(t) // booted from CD-ROM: nowhere to write Reports
	machine.SetCmdline("profile=quick")
	machine.InstallTool("stress-ng", StandInStressNGPass())

	res := machine.RunController(runTimeout)

	if res.ExitCode != 2 {
		t.Errorf("controller exit code %d, want 2 (final Report not delivered)", res.ExitCode)
	}
	m := haltScreen.FindStringSubmatch(res.Console)
	if m == nil {
		t.Fatalf("no full-screen Verdict and Run ID on the console; output:\n%s", res.Output)
	}
	if m[1] != "PASS" {
		t.Errorf("halt screen shows Verdict %s, want PASS", m[1])
	}
	if got := machine.EndOfRunActions(); len(got) != 0 {
		t.Errorf("end-of-Run actions %v, want none", got)
	}
}
