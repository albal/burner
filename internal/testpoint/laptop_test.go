package testpoint

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// SMBIOS chassis types (DSP0134).
const (
	chassisOther    = 1
	chassisDesktop  = 3
	chassisNotebook = 10
)

// laptopTestMachine is a fake machine with 8 online CPUs and the given SMBIOS
// chassis type, running a Profile whose only CPU workload is fp-simd for 4 s.
// profileExtra is added to the Profile's top level.
func laptopTestMachine(t *testing.T, c *Collector, chassisType int, profileExtra string) *Machine {
	t.Helper()
	m := NewMachine(t)
	m.SetCmdline("report_url=" + c.URL + " profile=" + cpuProfile(t, 4*time.Second, `workloads = ["fp-simd"]`, profileExtra))
	m.SetSMBIOS(SMBIOS{SystemSerial: "LAPTOP-1", ChassisType: chassisType})
	m.SetOnlineCPUs("0-7")
	m.InstallTool("stress-ng", StandInStressNGPass())
	return m
}

// instances returns the instance count of the first stressor in a stress-ng
// call ("--fp 2 ..." gives 2; 0 means one per online CPU).
func instances(t *testing.T, call string) int {
	t.Helper()
	fields := strings.Fields(call)
	if len(fields) < 2 {
		t.Fatalf("stress-ng call %q has no stressor", call)
	}
	n, err := strconv.Atoi(fields[1])
	if err != nil {
		t.Fatalf("stress-ng call %q: %v", call, err)
	}
	return n
}

// fpSIMDLoad returns the instance count of each stress-ng call.
func fpSIMDLoad(t *testing.T, calls []string) []int {
	t.Helper()
	var load []int
	for _, call := range calls {
		if got := stressors(call); strings.Join(got, " ") != "fp fma vecmath vecwide vecfp matrix" {
			t.Fatalf("stress-ng ran %v, want the fp-simd workload; call: %s", got, call)
		}
		load = append(load, instances(t, call))
	}
	return load
}

func TestHeavyWorkloadRampsUpInStepsOnALaptop(t *testing.T) {
	collector := StartCollector(t)
	machine := laptopTestMachine(t, collector, chassisNotebook, "")

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	if got := finalReport(t, collector).Verdict; got != "PASS" {
		t.Errorf("final Verdict %q, want PASS", got)
	}
	// 25%, 50% and 75% of the 8 CPUs, then full load (0: one per CPU).
	calls := machine.ToolCalls("stress-ng")
	if got, want := fpSIMDLoad(t, calls), []int{2, 4, 6, 0}; !slices.Equal(got, want) {
		t.Errorf("fp-simd ran with instances %v, want stepped ramp-up %v; calls:\n%s", got, want, strings.Join(calls, "\n"))
	}
}

func TestHeavyWorkloadRunsAtFullLoadOnADesktop(t *testing.T) {
	collector := StartCollector(t)
	machine := laptopTestMachine(t, collector, chassisDesktop, "")

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	calls := machine.ToolCalls("stress-ng")
	if got, want := fpSIMDLoad(t, calls), []int{0}; !slices.Equal(got, want) {
		t.Errorf("fp-simd ran with instances %v, want %v; calls:\n%s", got, want, strings.Join(calls, "\n"))
	}
	if !strings.Contains(calls[0], "--timeout 4s") {
		t.Errorf("want the whole 4s at full load: %s", calls[0])
	}
}

func TestABatteryIdentifiesALaptopWhateverItsChassisType(t *testing.T) {
	collector := StartCollector(t)
	machine := laptopTestMachine(t, collector, chassisOther, "")
	machine.AddPowerSupply("AC", "Mains", "")
	machine.AddPowerSupply("BAT0", "Battery", "")

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	if got, want := fpSIMDLoad(t, machine.ToolCalls("stress-ng")), []int{2, 4, 6, 0}; !slices.Equal(got, want) {
		t.Errorf("fp-simd ran with instances %v, want stepped ramp-up %v", got, want)
	}
}

func TestAWirelessMouseBatteryDoesNotMakeADesktopALaptop(t *testing.T) {
	collector := StartCollector(t)
	machine := laptopTestMachine(t, collector, chassisDesktop, "")
	machine.AddPowerSupply("hid-00:1f:20:aa:bb:cc-battery", "Battery", "Device")

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	if got, want := fpSIMDLoad(t, machine.ToolCalls("stress-ng")), []int{0}; !slices.Equal(got, want) {
		t.Errorf("fp-simd ran with instances %v, want full load %v", got, want)
	}
}

func TestFinalReportRecordsThatLaptopSafetyRulesApplied(t *testing.T) {
	collector := StartCollector(t)
	machine := laptopTestMachine(t, collector, chassisNotebook, "")
	machine.AddPowerSupply("BAT0", "Battery", "System")

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	final := finalReport(t, collector)
	if got := final.Get(t, "laptop_safety.heavy_workloads"); got != "ramp-up" {
		t.Errorf("laptop_safety.heavy_workloads = %v, want ramp-up; Report: %s", got, final.File)
	}
	var by []string
	for _, v := range final.List(t, "laptop_safety.detected_by") {
		by = append(by, v.(string))
	}
	if want := []string{"chassis type 10", "battery BAT0"}; !slices.Equal(by, want) {
		t.Errorf("laptop_safety.detected_by = %v, want %v", by, want)
	}
}

func TestDesktopFinalReportHasNoLaptopSafety(t *testing.T) {
	collector := StartCollector(t)
	machine := laptopTestMachine(t, collector, chassisDesktop, "")

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	if got := finalReport(t, collector).Get(t, "laptop_safety"); got != nil {
		t.Errorf("laptop_safety = %v, want absent on a desktop", got)
	}
}

func TestProfileCanSwitchOffTheRampUpOnLaptops(t *testing.T) {
	collector := StartCollector(t)
	machine := laptopTestMachine(t, collector, chassisNotebook, "[laptop]\nheavy_workloads = \"full\"\n")

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	if got, want := fpSIMDLoad(t, machine.ToolCalls("stress-ng")), []int{0}; !slices.Equal(got, want) {
		t.Errorf("fp-simd ran with instances %v, want full load %v", got, want)
	}
	final := finalReport(t, collector)
	if got := final.Get(t, "laptop_safety.heavy_workloads"); got != "full" {
		t.Errorf("laptop_safety.heavy_workloads = %v, want full", got)
	}
	if final.Verdict != "PASS" {
		t.Errorf("final Verdict %q, want PASS", final.Verdict)
	}
}

func TestProfileCanChooseABORTForHeavyWorkloadsOnLaptops(t *testing.T) {
	collector := StartCollector(t)
	machine := laptopTestMachine(t, collector, chassisNotebook, "[laptop]\nheavy_workloads = \"abort\"\n")

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	if calls := machine.ToolCalls("stress-ng"); len(calls) != 0 {
		t.Errorf("stress-ng ran on a laptop whose Profile says abort:\n%s", strings.Join(calls, "\n"))
	}
	final := finalReport(t, collector)
	if final.Verdict != "ABORT" {
		t.Errorf("final Verdict %q, want ABORT", final.Verdict)
	}
	assertAbortReasonMentions(t, final, "laptop")
	if got := final.Get(t, "laptop_safety.heavy_workloads"); got != "abort" {
		t.Errorf("laptop_safety.heavy_workloads = %v, want abort", got)
	}
}

func TestABORTForLaptopsDoesNotAffectADesktop(t *testing.T) {
	collector := StartCollector(t)
	machine := laptopTestMachine(t, collector, chassisDesktop, "[laptop]\nheavy_workloads = \"abort\"\n")

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	if got := finalReport(t, collector).Verdict; got != "PASS" {
		t.Errorf("final Verdict %q, want PASS", got)
	}
}

// laptopWarning matches the on-screen laptop warning.
var laptopWarning = regexp.MustCompile(`(?m)^WARNING: +laptop`)

func TestTechnicianProfileWarnsOnScreenBeforeHeavyWorkloadsOnALaptop(t *testing.T) {
	collector := StartCollector(t)
	machine := laptopTestMachine(t, collector, chassisNotebook, "technician = true\n")

	res := machine.RunController(runTimeout)
	if res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	warning := laptopWarning.FindStringIndex(res.Console)
	if warning == nil {
		t.Fatalf("console shows no laptop warning; console:\n%s", res.Console)
	}
	// Before CPU verification, where the heavy workload runs, starts.
	if test := strings.Index(res.Console, "Test:     cpu"); test < 0 || test < warning[0] {
		t.Errorf("laptop warning not shown before CPU verification; console:\n%s", res.Console)
	}
	for _, line := range strings.Split(res.Console, "\n") {
		if len(line) > 80 {
			t.Errorf("console line wider than 80 columns: %q", line)
		}
	}
}

func TestNoLaptopWarningForUnattendedProfilesOrDesktops(t *testing.T) {
	for name, tc := range map[string]struct {
		chassis int
		extra   string
	}{
		"unattended Profile on a laptop":  {chassisNotebook, ""},
		"technician Profile on a desktop": {chassisDesktop, "technician = true\n"},
	} {
		t.Run(name, func(t *testing.T) {
			collector := StartCollector(t)
			machine := laptopTestMachine(t, collector, tc.chassis, tc.extra)

			res := machine.RunController(runTimeout)
			if res.ExitCode != 0 {
				t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
			}
			if laptopWarning.MatchString(res.Console) {
				t.Errorf("console shows a laptop warning; console:\n%s", res.Console)
			}
		})
	}
}

func TestUSBRunWarnsOnScreenBeforeHeavyWorkloadsOnALaptop(t *testing.T) {
	machine := NewMachine(t)
	machine.MountReportPartition(DefaultReportPartition)
	// No report_url=: booted from USB or on a bench, so someone is there.
	machine.SetCmdline("profile=" + cpuProfile(t, 4*time.Second, `workloads = ["fp-simd"]`, ""))
	machine.SetSMBIOS(SMBIOS{SystemSerial: "LAPTOP-1", ChassisType: chassisNotebook})
	machine.SetOnlineCPUs("0-7")
	machine.InstallTool("stress-ng", StandInStressNGPass())

	res := machine.RunController(runTimeout)
	if res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	if !laptopWarning.MatchString(res.Console) {
		t.Errorf("console shows no laptop warning for a USB Run; console:\n%s", res.Console)
	}
}
