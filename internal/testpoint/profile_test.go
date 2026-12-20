package testpoint

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBuiltInProfileIsRecordedInEveryReport(t *testing.T) {
	for _, name := range []string{"quick", "standard", "burn-in"} {
		t.Run(name, func(t *testing.T) {
			collector := StartCollector(t)
			machine := NewMachine(t)
			machine.SetCmdline("report_url=" + collector.URL + " profile=" + name)
			machine.InstallTool("stress-ng", StandInStressNGPass())

			if res := machine.RunController(runTimeout); res.ExitCode != 0 {
				t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
			}
			reports := collector.OnlyRun(t)
			assertKinds(t, reports, "started", "final")
			for _, r := range reports {
				assertProfile(t, r, name, "4")
			}
			if got := reports[1].Verdict; got != "PASS" {
				t.Errorf("final Verdict %q, want PASS", got)
			}
		})
	}
}

func assertProfile(t *testing.T, r Report, name, version string) {
	t.Helper()
	p, _ := r.Fields["profile"].(map[string]any)
	if p["name"] != name || p["version"] != version {
		t.Errorf("%s: profile %v, want name %q version %q", r.File, p, name, version)
	}
}

func TestUnknownProfileEndsTheRunAsABORTWithAReason(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL + " profile=no-such-profile")
	machine.InstallTool("stress-ng", StandInStressNGPass())

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	reports := collector.OnlyRun(t)
	assertKinds(t, reports, "started", "final")
	final := reports[1]
	if final.Verdict != "ABORT" {
		t.Errorf("final Verdict %q, want ABORT", final.Verdict)
	}
	assertAbortReasonMentions(t, final, "no-such-profile")
	for _, r := range reports {
		assertProfile(t, r, "no-such-profile", "")
	}
}

func assertAbortReasonMentions(t *testing.T, r Report, want string) {
	t.Helper()
	reason, _ := r.Fields["abort_reason"].(string)
	if !strings.Contains(reason, want) {
		t.Errorf("%s: abort_reason %q, want it to mention %q", r.File, reason, want)
	}
}

// servePXEProfiles stands in for a PXE server's HTTP service, serving files by
// path. It is stopped when the test ends.
func servePXEProfiles(t *testing.T, files map[string]string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestProfileServedByThePXEServerIsUsed(t *testing.T) {
	pxe := servePXEProfiles(t, map[string]string{"/profiles/lane7.toml": `
name = "lane7"
version = "2024.3"

[cpu]
duration = "2m"
`})
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL + " profile=" + pxe + "/profiles/lane7.toml")
	machine.InstallTool("stress-ng", StandInStressNGPass())

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	reports := collector.OnlyRun(t)
	assertKinds(t, reports, "started", "final")
	for _, r := range reports {
		assertProfile(t, r, "lane7", "2024.3")
	}
	if got := reports[1].Verdict; got != "PASS" {
		t.Errorf("final Verdict %q, want PASS", got)
	}
}

func TestInvalidProfileEndsTheRunAsABORTWithAReason(t *testing.T) {
	pxe := servePXEProfiles(t, map[string]string{
		"/bad-syntax.toml":     "name = \"broken\"\nversion = 1 2\n",
		"/bad-end-of-run.toml": "name = \"x\"\nversion = \"1\"\nend_of_run = \"explode\"\n[cpu]\nduration = \"1m\"\n",
		"/misspelt.toml":       "name = \"x\"\nversion = \"1\"\n[cpu]\nduraton = \"1m\"\n",
	})
	for path, wantReason := range map[string]string{
		"/bad-syntax.toml":     "invalid Profile",
		"/bad-end-of-run.toml": "end_of_run",
		"/misspelt.toml":       "duraton",
		"/missing.toml":        "404",
	} {
		t.Run(strings.TrimPrefix(path, "/"), func(t *testing.T) {
			collector := StartCollector(t)
			machine := NewMachine(t)
			machine.SetCmdline("report_url=" + collector.URL + " profile=" + pxe + path)
			machine.InstallTool("stress-ng", StandInStressNGPass())

			if res := machine.RunController(runTimeout); res.ExitCode != 0 {
				t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
			}
			reports := collector.OnlyRun(t)
			assertKinds(t, reports, "started", "final")
			if got := reports[1].Verdict; got != "ABORT" {
				t.Errorf("final Verdict %q, want ABORT", got)
			}
			assertAbortReasonMentions(t, reports[1], wantReason)
		})
	}
}

func TestEndOfRunActionDefaultsToPoweroff(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL + " profile=quick")
	machine.InstallTool("stress-ng", StandInStressNGPass())

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	assertEndOfRunActions(t, machine, "poweroff")
}

func TestProfileSetsTheEndOfRunAction(t *testing.T) {
	for _, action := range []string{"poweroff", "reboot", "halt"} {
		t.Run(action, func(t *testing.T) {
			pxe := servePXEProfiles(t, map[string]string{"/p.toml": `
name = "lane"
version = "1"
end_of_run = "` + action + `"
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
			assertEndOfRunActions(t, machine, action)
		})
	}
}

func TestEndOfRunActionHappensAfterTheFinalReportIsDelivered(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL + " profile=quick")
	machine.InstallTool("stress-ng", StandInStressNGMismatch())
	// This poweroff refuses to run unless the Collector already holds a final Report.
	machine.InstallTool("poweroff", `ls "`+collector.Dir+`"/*/*-final.json >/dev/null 2>&1 || exit 1
`+StandInEndOfRunAction())

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	assertEndOfRunActions(t, machine, "poweroff")
}

func TestABORTedRunStillTakesTheEndOfRunAction(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL + " profile=no-such-profile")

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	assertEndOfRunActions(t, machine, "poweroff")
}

func TestFailedEndOfRunActionIsAnError(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL + " profile=quick")
	machine.InstallTool("stress-ng", StandInStressNGPass())
	machine.InstallTool("poweroff", "exit 1\n")

	if res := machine.RunController(runTimeout); res.ExitCode == 0 {
		t.Fatalf("controller exit code 0, want non-zero when the machine could not power off; output:\n%s", res.Output)
	}
	assertKinds(t, collector.OnlyRun(t), "started", "final")
}

func assertEndOfRunActions(t *testing.T, m *Machine, want ...string) {
	t.Helper()
	got := m.EndOfRunActions()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("end-of-Run actions %q, want %q", got, want)
	}
}

func TestHeartbeatSettingsComeFromTheProfile(t *testing.T) {
	pxe := servePXEProfiles(t, map[string]string{"/p.toml": `
name = "lane"
version = "1"
[heartbeat]
interval = "5s"
missed = 4
[cpu]
duration = "1m"
`})
	for selector, want := range map[string]map[string]any{
		"quick":         {"interval_seconds": 30.0, "missed": 3.0},
		pxe + "/p.toml": {"interval_seconds": 5.0, "missed": 4.0},
	} {
		t.Run(selector, func(t *testing.T) {
			collector := StartCollector(t)
			machine := NewMachine(t)
			machine.SetCmdline("report_url=" + collector.URL + " profile=" + selector)
			machine.InstallTool("stress-ng", StandInStressNGPass())

			if res := machine.RunController(runTimeout); res.ExitCode != 0 {
				t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
			}
			started := collector.OnlyRun(t)[0]
			hb, _ := started.Fields["heartbeat"].(map[string]any)
			for k, v := range want {
				if hb[k] != v {
					t.Errorf("started Report heartbeat.%s = %v, want %v (heartbeat %v)", k, hb[k], v, hb)
				}
			}
		})
	}
}

func TestWithoutProfileTheRunUsesStandard(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL)
	machine.InstallTool("stress-ng", StandInStressNGPass())

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	for _, r := range collector.OnlyRun(t) {
		assertProfile(t, r, "standard", "3")
	}
}
