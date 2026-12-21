package testpoint

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

// Short delivery retry settings so tests need not wait the real 10 minutes.
var fastRetry = []string{"-report-retry-window", "2s", "-report-retry-backoff", "50ms"}

// haltScreen matches the controller's full-screen halt: the Verdict and the
// Run ID shown on the console.
var haltScreen = regexp.MustCompile(`VERDICT: (PASS|FAIL|ABORT)[\s\S]*Run ID: ([0-9a-f-]{36})`)

// greenBackground matches an ANSI SGR sequence that sets a green background.
var greenBackground = regexp.MustCompile(`\x1b\[(?:\d+;)*42(?:;\d+)*m`)

func TestUndeliverableFinalReportHaltsShowingVerdictAndRunID(t *testing.T) {
	machine := NewMachine(t)
	machine.SetCmdline("report_url=http://" + UnusedAddress(t))
	machine.InstallTool("stress-ng", StandInStressNGPass())

	res := machine.RunController(runTimeout, fastRetry...)

	if res.ExitCode == 0 {
		t.Errorf("controller exit code 0, want non-zero when the final Report was not delivered")
	}
	m := haltScreen.FindStringSubmatch(res.Output)
	if m == nil {
		t.Fatalf("no full-screen Verdict and Run ID on the console; output:\n%s", res.Output)
	}
	if m[1] != "PASS" {
		t.Errorf("halt screen shows Verdict %s, want PASS", m[1])
	}
	if !greenBackground.MatchString(res.Output) {
		t.Errorf("halt screen is not colour-coded green for PASS; output:\n%q", res.Output)
	}
	if got := machine.EndOfRunActions(); len(got) != 1 || got[0] != "halt" {
		t.Errorf("end-of-Run actions %v, want [halt] after the halt screen", got)
	}
}

func TestReportsReachACollectorThatIsBrieflyUnavailable(t *testing.T) {
	addr := UnusedAddress(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=http://" + addr)
	machine.InstallTool("stress-ng", StandInStressNGPass())

	controller := machine.StartController(runTimeout, "-report-retry-window", "20s", "-report-retry-backoff", "50ms")
	time.Sleep(500 * time.Millisecond) // the controller is already retrying
	collector := StartCollector(t, OnAddress(addr))
	res := controller.Wait()

	if res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	reports := collector.OnlyRun(t)
	assertKinds(t, reports, "started", "final")
	if got := reports[1].Verdict; got != "PASS" {
		t.Errorf("final Verdict %q, want PASS", got)
	}
	if haltScreen.MatchString(res.Output) {
		t.Errorf("controller showed the halt screen although its Reports were delivered")
	}
}

func TestReportCAEnablesHTTPSToTheCollector(t *testing.T) {
	ca := NewTestCA(t)
	collector := StartCollector(t, WithTLS(ca))
	if !strings.HasPrefix(collector.URL, "https://") {
		t.Fatalf("Collector URL %q, want https://", collector.URL)
	}
	machine := NewMachine(t)
	machine.WriteFile("/etc/burner/report-ca.pem", ca.CAPEM)
	machine.SetCmdline("report_url=" + collector.URL + " report_ca=/etc/burner/report-ca.pem")
	machine.InstallTool("stress-ng", StandInStressNGPass())

	res := machine.RunController(runTimeout, fastRetry...)

	if res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	assertKinds(t, collector.OnlyRun(t), "started", "final")
}

func TestWithoutReportCAAnHTTPSCollectorIsNotTrusted(t *testing.T) {
	ca := NewTestCA(t)
	collector := StartCollector(t, WithTLS(ca))
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL)
	machine.InstallTool("stress-ng", StandInStressNGPass())

	res := machine.RunController(runTimeout, fastRetry...)

	if res.ExitCode == 0 {
		t.Errorf("controller exit code 0, want non-zero: it must not trust a CA it was not given")
	}
	if runs := collector.Runs(t); len(runs) != 0 {
		t.Errorf("collector received %d Run(s) from an untrusting controller, want 0", len(runs))
	}
	if !haltScreen.MatchString(res.Output) {
		t.Errorf("no halt screen; output:\n%s", res.Output)
	}
}
