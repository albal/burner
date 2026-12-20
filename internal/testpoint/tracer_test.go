package testpoint

import (
	"testing"
	"time"
)

func TestMain(m *testing.M) { Main(m) }

const runTimeout = 30 * time.Second

func TestPassingCPUVerificationGivesPASS(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("BOOT_IMAGE=/vmlinuz quiet report_url=" + collector.URL)
	machine.InstallTool("stress-ng", StandInStressNGPass())

	res := machine.RunController(runTimeout)

	if res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	reports := collector.OnlyRun(t)
	assertKinds(t, reports, "started", "final")
	if got := reports[1].Verdict; got != "PASS" {
		t.Errorf("final Verdict %q, want PASS", got)
	}
}

func TestCPUVerificationMismatchGivesFAIL(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("BOOT_IMAGE=/vmlinuz report_url=" + collector.URL)
	machine.InstallTool("stress-ng", StandInStressNGMismatch())

	res := machine.RunController(runTimeout)

	if res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	reports := collector.OnlyRun(t)
	assertKinds(t, reports, "started", "final")
	final := reports[1]
	if final.Verdict != "FAIL" {
		t.Errorf("final Verdict %q, want FAIL", final.Verdict)
	}
	// The default Profile runs stress-ng once per workload, and the stand-in
	// reports one mismatch every time.
	errs, _ := final.Fields["errors"].(map[string]any)
	if got := errs["verification_mismatches"]; got != 4.0 {
		t.Errorf("errors.verification_mismatches = %v, want 4 (one per workload)", got)
	}
}

func TestEveryReportCarriesRunIDAndSchemaVersion(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL)
	machine.InstallTool("stress-ng", StandInStressNGPass())

	for range 2 {
		if res := machine.RunController(runTimeout); res.ExitCode != 0 {
			t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
		}
	}

	runs := collector.Runs(t)
	if len(runs) != 2 {
		t.Fatalf("collector has %d Runs, want 2 (one per boot)", len(runs))
	}
	for runID, reports := range runs {
		assertKinds(t, reports, "started", "final")
		for _, r := range reports {
			if r.SchemaVersion != 1 {
				t.Errorf("%s: schema_version %d, want 1", r.File, r.SchemaVersion)
			}
			if r.RunID != runID {
				t.Errorf("%s: run_id %q, but the Collector keyed it under Run %q", r.File, r.RunID, runID)
			}
		}
	}
}

func TestCPUToolErrorIsNotPASS(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL)
	machine.InstallTool("stress-ng", StandInStressNGError())

	res := machine.RunController(runTimeout)

	if res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	reports := collector.OnlyRun(t)
	assertKinds(t, reports, "started", "final")
	if got := reports[1].Verdict; got != "ABORT" {
		t.Errorf("final Verdict %q, want ABORT when the tool could not complete", got)
	}
}

func TestReportURLMayBeQuotedOnTheKernelCommandLine(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline(`BOOT_IMAGE=/vmlinuz "report_url=` + collector.URL + `" console=ttyS0,115200`)
	machine.InstallTool("stress-ng", StandInStressNGPass())

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	assertKinds(t, collector.OnlyRun(t), "started", "final")
}

func assertKinds(t *testing.T, reports []Report, want ...string) {
	t.Helper()
	var got []string
	for _, r := range reports {
		got = append(got, r.Kind)
	}
	if len(got) != len(want) {
		t.Fatalf("Report kinds %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Report kinds %v, want %v", got, want)
		}
	}
}
