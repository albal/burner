package testpoint

import (
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// cpuProfile serves a Profile with the given extra TOML (e.g. a [thermal]
// table or cpu.workloads) on top of short Heartbeat settings, returning its
// URL for profile=.
func cpuProfile(t *testing.T, cpuDuration time.Duration, cpuExtra, extra string) string {
	t.Helper()
	pxe := servePXEProfiles(t, map[string]string{"/cpu.toml": fmt.Sprintf(`
name = "cpu-test"
version = "1"
%s
[heartbeat]
interval = "%v"
missed = %d
[cpu]
duration = "%v"
%s
`, extra, testHeartbeatInterval, testHeartbeatMissed, cpuDuration, cpuExtra)})
	return pxe + "/cpu.toml"
}

// stressors returns the stress-ng stressors an invocation runs: its
// "--<name> <instances>" options, leaving out the other options.
func stressors(call string) []string {
	var names []string
	fields := strings.Fields(call)
	for i, f := range fields {
		name, ok := strings.CutPrefix(f, "--")
		if !ok || strings.Contains(name, "-") || i+1 >= len(fields) {
			continue
		}
		if _, err := strconv.Atoi(fields[i+1]); err == nil {
			names = append(names, name)
		}
	}
	return names
}

func TestProfileSelectsVerifiedCPUWorkloads(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL + " profile=" + cpuProfile(t, 4*time.Second,
		`workloads = ["integer", "cache", "fp-simd", "mixed"]`, ""))
	machine.InstallTool("stress-ng", StandInStressNGPass())

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	if got := finalReport(t, collector).Verdict; got != "PASS" {
		t.Errorf("final Verdict %q, want PASS", got)
	}

	calls := machine.ToolCalls("stress-ng")
	// One stress-ng run per workload, in Profile order, each with stressors
	// that verify their results (see stress-ng --verifiable).
	want := [][]string{
		{"cpu", "intmath", "bitops"},
		{"cacheline", "l1cache"},
		{"fp", "fma", "vecmath", "vecwide", "vecfp", "matrix"},
		{"cpu", "cacheline", "stream", "vm"},
	}
	if len(calls) != len(want) {
		t.Fatalf("stress-ng ran %d times, want once per workload (%d); calls:\n%s", len(calls), len(want), strings.Join(calls, "\n"))
	}
	for i, call := range calls {
		if got := stressors(call); strings.Join(got, " ") != strings.Join(want[i], " ") {
			t.Errorf("workload %d ran stressors %v, want %v; call: %s", i, got, want[i], call)
		}
		if !strings.Contains(" "+call+" ", " --verify ") {
			t.Errorf("workload %d ran without --verify: %s", i, call)
		}
		// CPU verification's duration is shared between the workloads.
		if !strings.Contains(call, "--timeout 1s") {
			t.Errorf("workload %d: want --timeout 1s (4s shared by 4 workloads): %s", i, call)
		}
	}
}

func TestProfileWithoutWorkloadsRunsThemAll(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL + " profile=quick")
	machine.InstallTool("stress-ng", StandInStressNGPass())

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	if calls := machine.ToolCalls("stress-ng"); len(calls) != 4 {
		t.Errorf("stress-ng ran %d times, want once for each of the 4 workloads; calls:\n%s", len(calls), strings.Join(calls, "\n"))
	}
}

func TestUnknownWorkloadIsAnInvalidProfile(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL + " profile=" + cpuProfile(t, time.Minute, `workloads = ["integer", "avx9000"]`, ""))
	machine.InstallTool("stress-ng", StandInStressNGPass())

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	final := finalReport(t, collector)
	if final.Verdict != "ABORT" {
		t.Errorf("final Verdict %q, want ABORT", final.Verdict)
	}
	assertAbortReasonMentions(t, final, "avx9000")
	if calls := machine.ToolCalls("stress-ng"); len(calls) != 0 {
		t.Errorf("stress-ng ran with an invalid Profile: %v", calls)
	}
}

func TestMismatchInAnyWorkloadGivesFAIL(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL + " profile=" + cpuProfile(t, 2*time.Second, `workloads = ["integer", "fp-simd"]`, ""))
	// Only the FP/SIMD run finds a mismatch.
	machine.InstallTool("stress-ng", `case "$*" in *--vecmath*) :;; *) `+StandInStressNGPass()+`;; esac
`+StandInStressNGMismatch())

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	final := finalReport(t, collector)
	if final.Verdict != "FAIL" {
		t.Errorf("final Verdict %q, want FAIL", final.Verdict)
	}
	if got := final.Get(t, "errors.verification_mismatches"); got != 1.0 {
		t.Errorf("errors.verification_mismatches = %v, want 1", got)
	}
}

// finalReport returns the final Report of the Collector's only Run.
func finalReport(t *testing.T, c *Collector) Report {
	t.Helper()
	reports := c.OnlyRun(t)
	if last := reports[len(reports)-1]; last.Kind == "final" {
		return last
	}
	t.Fatalf("Report kinds %v, want a final Report last", kinds(reports))
	return Report{}
}

// thermalTable is a Profile [thermal] table with a fast poll, so tests see a
// temperature change within a fraction of a second.
const thermalTable = `
[thermal]
critical_celsius = 90
poll_interval = "50ms"
`

// coolMachine is a fake Intel machine running well below 90 °C, with readable
// MSRs reporting no throttling.
func coolMachine(t *testing.T, c *Collector, profileURL string) *Machine {
	m := NewMachine(t)
	m.SetCmdline("report_url=" + c.URL + " profile=" + profileURL)
	m.AddHwmonTemp("hwmon0", "acpitz", "temp1", "", 40000)
	m.AddHwmonTemp("hwmon1", "coretemp", "temp1", "Package id 0", 62000)
	m.AddHwmonTemp("hwmon1", "coretemp", "temp2", "Core 0", 60000)
	m.SetLockdown("[none] integrity confidentiality")
	m.SetMSR(0, msrThermStatus, 0)
	return m
}

func TestReachingCriticalTemperatureStopsTheRunAsABORT(t *testing.T) {
	collector := StartCollector(t)
	machine := coolMachine(t, collector, cpuProfile(t, time.Minute, "", thermalTable))
	machine.InstallTool("stress-ng", StandInStressNGHang())

	controller := machine.StartController(runTimeout)
	collector.WaitForReport(t, "heartbeat", 10*time.Second)
	// The package heats up to the Profile's critical temperature mid-Run.
	machine.AddHwmonTemp("hwmon1", "coretemp", "temp1", "Package id 0", 90000)
	start := time.Now()
	res := controller.Wait()

	if res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	if waited := time.Since(start); waited > 5*time.Second {
		t.Errorf("Run took %v to stop after reaching the critical temperature", waited)
	}
	final := finalReport(t, collector)
	if final.Verdict != "ABORT" {
		t.Errorf("final Verdict %q, want ABORT", final.Verdict)
	}
	assertAbortReasonMentions(t, final, "critical temperature")
	assertAbortReasonMentions(t, final, "Package id 0")
	if got := machine.EndOfRunActions(); len(got) != 1 || got[0] != "poweroff" {
		t.Errorf("end-of-Run actions %v, want [poweroff]", got)
	}
}

func TestStayingBelowCriticalTemperatureCanPASS(t *testing.T) {
	collector := StartCollector(t)
	machine := coolMachine(t, collector, cpuProfile(t, time.Minute, "", thermalTable))
	machine.AddHwmonTemp("hwmon1", "coretemp", "temp1", "Package id 0", 89000)
	machine.InstallTool("stress-ng", StandInStressNGPassAfter(300*time.Millisecond))

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	final := finalReport(t, collector)
	if final.Verdict != "PASS" {
		t.Errorf("final Verdict %q, want PASS; abort_reason %v", final.Verdict, final.Get(t, "abort_reason"))
	}
	if w := final.List(t, "warnings"); len(w) != 0 {
		t.Errorf("warnings %v, want none", w)
	}
}

func TestThrottlingBelowCriticalTemperatureGivesPASSWithAWarning(t *testing.T) {
	collector := StartCollector(t)
	machine := coolMachine(t, collector, cpuProfile(t, time.Minute, "", thermalTable))
	machine.InstallTool("stress-ng", StandInStressNGPassAfter(1500*time.Millisecond))

	controller := machine.StartController(runTimeout)
	collector.WaitForReport(t, "heartbeat", 10*time.Second)
	// Mid-Run the package warms up and the CPU throttles, then recovers,
	// all below the critical temperature.
	machine.AddHwmonTemp("hwmon1", "coretemp", "temp1", "Package id 0", 87000)
	machine.SetMSR(0, msrThermStatus, thermStatusThermal|thermStatusPROCHOT)
	time.Sleep(300 * time.Millisecond)
	machine.AddHwmonTemp("hwmon1", "coretemp", "temp1", "Package id 0", 70000)
	machine.SetMSR(0, msrThermStatus, 0)
	res := controller.Wait()

	if res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	assertThrottleWarning(t, finalReport(t, collector), true)
}

func TestOperatorStopEndsTheRunAsABORTAndStillDeliversIt(t *testing.T) {
	for name, sig := range map[string]syscall.Signal{"SIGTERM": syscall.SIGTERM, "SIGINT": syscall.SIGINT} {
		t.Run(name, func(t *testing.T) {
			collector := StartCollector(t)
			machine := coolMachine(t, collector, cpuProfile(t, time.Minute, "", thermalTable))
			machine.InstallTool("stress-ng", StandInStressNGHang())

			controller := machine.StartController(runTimeout)
			collector.WaitForReport(t, "heartbeat", 10*time.Second)
			controller.Signal(sig)
			res := controller.Wait()

			if res.ExitCode != 0 {
				t.Fatalf("controller exit code %d, want 0 (final Report delivered); output:\n%s", res.ExitCode, res.Output)
			}
			final := finalReport(t, collector)
			if final.Verdict != "ABORT" {
				t.Errorf("final Verdict %q, want ABORT", final.Verdict)
			}
			assertAbortReasonMentions(t, final, "operator stop")
			assertAbortReasonMentions(t, final, name)
			if got := machine.EndOfRunActions(); len(got) != 1 || got[0] != "poweroff" {
				t.Errorf("end-of-Run actions %v, want [poweroff]", got)
			}
		})
	}
}

func TestStressorThatFailsToRunIsABORTNotFAIL(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL + " profile=quick")
	machine.InstallTool("stress-ng", StandInStressNGStressorFailed())

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	final := finalReport(t, collector)
	if final.Verdict != "ABORT" {
		t.Errorf("final Verdict %q, want ABORT: no verification failure was reported", final.Verdict)
	}
	if got := final.Get(t, "errors.verification_mismatches"); got != 0.0 {
		t.Errorf("errors.verification_mismatches = %v, want 0", got)
	}
	assertAbortReasonMentions(t, final, "CPU verification")
}

// assertThrottleWarning checks that the final Report is PASS with exactly
// one warning, about thermal throttling, or (want false) none.
func assertThrottleWarning(t *testing.T, final Report, want bool) {
	t.Helper()
	if final.Verdict != "PASS" {
		t.Errorf("final Verdict %q, want PASS; abort_reason %v", final.Verdict, final.Get(t, "abort_reason"))
	}
	warnings := final.List(t, "warnings")
	switch {
	case !want && len(warnings) != 0:
		t.Errorf("warnings %v, want none", warnings)
	case want && (len(warnings) != 1 || !strings.Contains(fmt.Sprint(warnings[0]), "thermal throttling")):
		t.Errorf("warnings %v, want one about thermal throttling", warnings)
	case want && strings.Contains(fmt.Sprint(warnings[0]), "stage"):
		// Stage means only Stage A or B; the watch covers RAM verification too.
		t.Errorf("warning %q calls a test a stage (Stage means Stage A or B)", warnings[0])
	}
}

func TestThrottlingBetweenPollsIsCaught(t *testing.T) {
	for name, throttle := range map[string]func(m *Machine){
		"core thermal log bit": func(m *Machine) { m.SetMSR(0, msrThermStatus, thermStatusThermalLog) },
		"package PROCHOT log bit": func(m *Machine) {
			m.SetMSR(0, msrPackageThermStatus, thermStatusPROCHOTLog)
		},
		"kernel core throttle count":    func(m *Machine) { m.SetThrottleCounts(0, 3, 0) },
		"kernel package throttle count": func(m *Machine) { m.SetThrottleCounts(0, 0, 1) },
	} {
		t.Run(name, func(t *testing.T) {
			collector := StartCollector(t)
			machine := coolMachine(t, collector, cpuProfile(t, time.Minute, "", thermalTable))
			machine.SetMSR(0, msrPackageThermStatus, 0)
			machine.SetThrottleCounts(0, 0, 0)
			machine.InstallTool("stress-ng", StandInStressNGPassAfter(time.Second))

			controller := machine.StartController(runTimeout)
			collector.WaitForReport(t, "heartbeat", 10*time.Second)
			// The CPU throttled and recovered between two polls: only the
			// sticky record of it remains.
			throttle(machine)
			if res := controller.Wait(); res.ExitCode != 0 {
				t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
			}
			assertThrottleWarning(t, finalReport(t, collector), true)
		})
	}
}

func TestThrottlingRecordedBeforeTheRunDoesNotWarn(t *testing.T) {
	collector := StartCollector(t)
	machine := coolMachine(t, collector, cpuProfile(t, time.Minute, "", thermalTable))
	machine.SetMSR(0, msrThermStatus, thermStatusThermalLog)
	machine.SetMSR(0, msrPackageThermStatus, thermStatusPROCHOTLog)
	machine.SetThrottleCounts(0, 7, 2)
	machine.InstallTool("stress-ng", StandInStressNGPassAfter(300*time.Millisecond))

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	assertThrottleWarning(t, finalReport(t, collector), false)
}
