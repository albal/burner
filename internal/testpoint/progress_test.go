package testpoint

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestProgressScreenShowsProfileTestElapsedTimeAndTemperatures(t *testing.T) {
	machine := NewMachine(t)
	machine.MountReportPartition(DefaultReportPartition)
	machine.SetCmdline("console=ttyS0,115200n8 profile=" + fastHeartbeatProfile(t, time.Minute))
	machine.AddHwmonTemp("hwmon0", "acpitz", "temp1", "", 27800)
	machine.AddHwmonTemp("hwmon1", "coretemp", "temp1", "Package id 0", 45000)
	machine.InstallTool("stress-ng", StandInStressNGPassAfter(time.Second))

	res := machine.RunController(runTimeout)

	if res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	for _, want := range []*regexp.Regexp{
		regexp.MustCompile(`Profile: +fast-heartbeat v1`),
		regexp.MustCompile(`Test: +cpu`),
		regexp.MustCompile(`Elapsed: +0:00:0[1-9]`), // updated while the 1 s test runs
		regexp.MustCompile(`acpitz temp1 27\.8 C`),
		regexp.MustCompile(`coretemp Package id 0 45\.0 C`),
		regexp.MustCompile(`Verdict: +PASS`),
	} {
		if !want.MatchString(res.Console) {
			t.Errorf("console does not match %q; console:\n%s", want, res.Console)
		}
	}
	// A serial console shows it as is: plain lines, no escape sequences, none
	// wider than 80 columns.
	if strings.Contains(res.Console, "\x1b") {
		t.Errorf("console holds escape sequences; console:\n%q", res.Console)
	}
	for _, line := range strings.Split(res.Console, "\n") {
		if len(line) > 80 {
			t.Errorf("console line wider than 80 columns: %q", line)
		}
	}
}

func TestProgressScreenShowsTheAbortReasonAsWritten(t *testing.T) {
	machine := NewMachine(t)
	partition := machine.MountReportPartition(DefaultReportPartition)
	machine.SetCmdline("profile=quick")
	machine.InstallTool("stress-ng", StandInStressNGError())

	res := machine.RunController(runTimeout)

	if res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	reason, _ := partition.OnlyRun(t)[1].Get(t, "abort_reason").(string)
	if reason == "" {
		t.Fatalf("final Report has no abort_reason")
	}
	// The reason may wrap across lines, by words, and reads as written.
	m := regexp.MustCompile(`(?m)^Reason: +(.*(?:\n {10}.*)*)`).FindStringSubmatch(res.Console)
	if m == nil {
		t.Fatalf("console shows no abort reason; console:\n%s", res.Console)
	}
	if shown := strings.Join(strings.Fields(m[1]), " "); shown != reason {
		t.Errorf("console shows abort reason %q, want %q", shown, reason)
	}
}
