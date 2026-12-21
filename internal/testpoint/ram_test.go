package testpoint

import (
	"fmt"
	"testing"
	"time"
)

// ramProfile serves a Profile with minimal CPU verification followed by extra
// TOML (the [ram] and [ecc] tables under test) and returns its profile=
// selector.
func ramProfile(t *testing.T, extra string) string {
	t.Helper()
	pxe := servePXEProfiles(t, map[string]string{"/ram.toml": `
name = "ram-lane"
version = "1"
[cpu]
duration = "1m"
` + extra})
	return pxe + "/ram.toml"
}

// runToFinal boots the fake machine with the given Profile selector, expects
// the Run to deliver started and final Reports, and returns the final one.
func runToFinal(t *testing.T, machine *Machine, collector *Collector, selector string) Report {
	t.Helper()
	machine.SetCmdline("report_url=" + collector.URL + " profile=" + selector)
	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	reports := collector.OnlyRun(t)
	assertKinds(t, reports, "started", "final")
	return reports[1]
}

func TestProfileSetsHowMuchFreeRAMStressapptestTests(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.InstallTool("stress-ng", StandInStressNGPass())
	machine.SetFreeRAM(8000)

	final := runToFinal(t, machine, collector, ramProfile(t, `
[ram]
free_percent = 50
stressapptest = "2m"
`))

	if final.Verdict != "PASS" {
		t.Errorf("final Verdict %q, want PASS", final.Verdict)
	}
	assertToolCalls(t, machine, "stressapptest", "-M 4000 -s 120 -W --no_timestamps")
	assertToolCalls(t, machine, "memtester")
	assertJSON(t, final, "ram.tested_mb", 4000.0)
}

func TestStressapptestMiscompareGivesFAILWithTheFirstFailingAddress(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.InstallTool("stress-ng", StandInStressNGPass())
	machine.InstallTool("stressapptest", StandInStressapptestMiscompare())

	final := runToFinal(t, machine, collector, ramProfile(t, `
[ram]
stressapptest = "2m"
`))

	if final.Verdict != "FAIL" {
		t.Errorf("final Verdict %q, want FAIL", final.Verdict)
	}
	assertJSON(t, final, "errors.verification_mismatches", 2.0)
	assertJSON(t, final, "first_failing_address", map[string]any{
		"tool":             "stressapptest",
		"physical_address": "0x1234567008",
		"virtual_address":  "0x7f3c1a2b4008",
	})
}

func TestStressapptestProceduralErrorIsABORT(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.InstallTool("stress-ng", StandInStressNGPass())
	machine.InstallTool("stressapptest", StandInStressapptestProceduralError())

	final := runToFinal(t, machine, collector, ramProfile(t, `
[ram]
stressapptest = "2m"
`))

	if final.Verdict != "ABORT" {
		t.Errorf("final Verdict %q, want ABORT", final.Verdict)
	}
	assertAbortReasonMentions(t, final, "procedural errors")
}

func TestProfileSetsHowMuchFreeRAMMemtesterTestsAndForHowManyLoops(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.InstallTool("stress-ng", StandInStressNGPass())
	machine.SetFreeRAM(10000)

	final := runToFinal(t, machine, collector, ramProfile(t, `
[ram]
free_percent = 80
memtester_loops = 2
`))

	if final.Verdict != "PASS" {
		t.Errorf("final Verdict %q, want PASS", final.Verdict)
	}
	assertToolCalls(t, machine, "memtester", "8000M 2")
	assertToolCalls(t, machine, "stressapptest")
}

func TestMemtesterFailureGivesFAILWithTheFirstFailingBufferOffset(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.InstallTool("stress-ng", StandInStressNGPass())
	machine.InstallTool("memtester", StandInMemtesterFailure())

	final := runToFinal(t, machine, collector, ramProfile(t, `
[ram]
memtester_loops = 1
`))

	if final.Verdict != "FAIL" {
		t.Errorf("final Verdict %q, want FAIL", final.Verdict)
	}
	assertJSON(t, final, "errors.verification_mismatches", 2.0)
	// memtester reports offsets into its own buffer, not physical addresses.
	assertJSON(t, final, "first_failing_address", map[string]any{
		"tool":          "memtester",
		"buffer_offset": "0x0a3f1c08",
	})
}

func TestMemtesterThatCannotStartIsABORT(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.InstallTool("stress-ng", StandInStressNGPass())
	machine.InstallTool("memtester", StandInMemtesterCannotStart())

	final := runToFinal(t, machine, collector, ramProfile(t, `
[ram]
memtester_loops = 1
`))

	if final.Verdict != "ABORT" {
		t.Errorf("final Verdict %q, want ABORT", final.Verdict)
	}
	assertAbortReasonMentions(t, final, "memtester")
}

func assertToolCalls(t *testing.T, m *Machine, tool string, want ...string) {
	t.Helper()
	got := m.ToolCalls(tool)
	if len(got) != len(want) {
		t.Errorf("%s calls %q, want %q", tool, got, want)
		return
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%s calls %q, want %q", tool, got, want)
			return
		}
	}
}

func TestBuiltInProfilesVerifyRAM(t *testing.T) {
	for _, name := range []string{"quick", "standard", "burn-in"} {
		t.Run(name, func(t *testing.T) {
			collector := StartCollector(t)
			machine := NewMachine(t)
			machine.InstallTool("stress-ng", StandInStressNGPass())

			final := runToFinal(t, machine, collector, name)

			if final.Verdict != "PASS" {
				t.Errorf("final Verdict %q, want PASS", final.Verdict)
			}
			if calls := machine.ToolCalls("stressapptest"); len(calls) != 1 {
				t.Errorf("stressapptest calls %q, want one", calls)
			}
			assertJSON(t, final, "ram.tested_mb", 3686.0) // 90% of 4096 MiB free
		})
	}
}

// fastHeartbeatRAMProfile serves a Profile with short Heartbeat settings, a
// 1s of CPU verification and stressapptest for the given duration.
func fastHeartbeatRAMProfile(t *testing.T, stressapptest time.Duration) string {
	pxe := servePXEProfiles(t, map[string]string{"/fast-ram.toml": fmt.Sprintf(`
name = "fast-heartbeat-ram"
version = "1"
[heartbeat]
interval = "%v"
missed = %d
[cpu]
duration = "1s"
[ram]
stressapptest = "%v"
`, testHeartbeatInterval, testHeartbeatMissed, stressapptest)})
	return pxe + "/fast-ram.toml"
}

func TestRAMVerificationKeepsHeartbeating(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.InstallTool("stress-ng", StandInStressNGPass())
	// stressapptest runs for several missed-Heartbeat timeouts.
	machine.InstallTool("stressapptest", fmt.Sprintf("sleep %.3f\n", (3*testHeartbeatTimeout).Seconds())+StandInStressapptestPass())
	machine.SetCmdline("report_url=" + collector.URL + " profile=" + fastHeartbeatRAMProfile(t, time.Minute))

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	time.Sleep(2 * testHeartbeatTimeout) // let any wrongly armed timeout fire

	reports := collector.OnlyRun(t)
	if got := collector.RunVerdict(t, reports); got != "PASS" {
		t.Errorf("Collector's Verdict %q, want PASS; kinds %v", got, kinds(reports))
	}
	ramHeartbeats := 0
	for _, r := range reports {
		if progress, _ := r.Fields["progress"].(map[string]any); progress["test"] == "ram" {
			ramHeartbeats++
		}
	}
	if ramHeartbeats == 0 {
		t.Errorf("no Heartbeat with progress.test \"ram\"; kinds %v", kinds(reports))
	}
}

func TestHangingRAMToolEndsAsABORT(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.InstallTool("stress-ng", StandInStressNGPass())
	machine.InstallTool("stressapptest", "exec sleep 3600\n")
	machine.SetCmdline("report_url=" + collector.URL + " profile=" + fastHeartbeatRAMProfile(t, time.Second))

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0 (Run reached a Verdict); output:\n%s", res.ExitCode, res.Output)
	}
	reports := collector.OnlyRun(t)
	if got := collector.RunVerdict(t, reports); got != "ABORT" {
		t.Errorf("Collector's Verdict for a Run whose RAM tool hung: %q, want ABORT; kinds %v", got, kinds(reports))
	}
	if final := reports[len(reports)-1]; final.Kind == "final" {
		assertAbortReasonMentions(t, final, "stressapptest")
	}
}
