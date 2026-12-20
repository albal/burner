package testpoint

import "testing"

func TestInjectedRunGivesFAILAndIsFlaggedInEveryReport(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL + " profile=inject")
	// stress-ng passes, so the FAIL can only come from injection.
	machine.InstallTool("stress-ng", StandInStressNGPass())

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	reports := collector.OnlyRun(t)
	assertKinds(t, reports, "started", "final")
	final := reports[1]
	if final.Verdict != "FAIL" {
		t.Errorf("final Verdict %q, want FAIL", final.Verdict)
	}
	errs, _ := final.Fields["errors"].(map[string]any)
	if got := errs["verification_mismatches"]; got != 1.0 {
		t.Errorf("errors.verification_mismatches = %v, want 1 (the injected mismatch)", got)
	}
	for _, r := range reports {
		assertProfile(t, r, "inject", "1")
		assertInjected(t, r, true)
	}
}

func TestRunsWithoutInjectionAreNeverFlaggedInjected(t *testing.T) {
	for name, stressNG := range map[string]string{
		"pass":     StandInStressNGPass(),
		"mismatch": StandInStressNGMismatch(),
	} {
		t.Run(name, func(t *testing.T) {
			collector := StartCollector(t)
			machine := NewMachine(t)
			machine.SetCmdline("report_url=" + collector.URL + " profile=quick")
			machine.InstallTool("stress-ng", stressNG)

			if res := machine.RunController(runTimeout); res.ExitCode != 0 {
				t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
			}
			reports := collector.OnlyRun(t)
			assertKinds(t, reports, "started", "final")
			for _, r := range reports {
				assertInjected(t, r, false)
			}
		})
	}
}

func TestProfileInjectSettingMakesAnInjectedRun(t *testing.T) {
	pxe := servePXEProfiles(t, map[string]string{"/p.toml": `
name = "lane-inject"
version = "1"
inject = true
[cpu]
duration = "1m"
`})
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL + " profile=" + pxe + "/p.toml")
	machine.InstallTool("stress-ng", StandInStressNGPass())

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	reports := collector.OnlyRun(t)
	assertKinds(t, reports, "started", "final")
	if got := reports[1].Verdict; got != "FAIL" {
		t.Errorf("final Verdict %q, want FAIL", got)
	}
	for _, r := range reports {
		assertInjected(t, r, true)
	}
}

// assertInjected checks a Report's injected flag. Every Report carries it, so
// a Collector never has to infer it from its absence.
func assertInjected(t *testing.T, r Report, want bool) {
	t.Helper()
	got, ok := r.Fields["injected"].(bool)
	if !ok || got != want {
		t.Errorf("%s: injected = %v (present %v), want %v", r.File, r.Fields["injected"], ok, want)
	}
}
