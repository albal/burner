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
	assertProfile(t, final, "quick", "1")
	summary := partition.Summary(t, final.RunID)
	for _, want := range []string{"FAIL", final.RunID, "quick", "verification mismatches: 1"} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary does not mention %q:\n%s", want, summary)
		}
	}
	if got := machine.EndOfRunActions(); len(got) != 1 || got[0] != "poweroff" {
		t.Errorf("end-of-Run actions %v, want [poweroff]", got)
	}
}
