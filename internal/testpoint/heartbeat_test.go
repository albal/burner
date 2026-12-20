package testpoint

import (
	"fmt"
	"testing"
	"time"
)

// A Profile with short Heartbeat settings, so tests don't wait the real
// 30 s interval and 3 missed Heartbeats.
const (
	testHeartbeatInterval = 200 * time.Millisecond
	testHeartbeatMissed   = 5
	testHeartbeatTimeout  = testHeartbeatMissed * testHeartbeatInterval
)

// fastHeartbeatProfile serves a Profile with short Heartbeat settings and
// the given CPU duration, returning its URL for profile=.
func fastHeartbeatProfile(t *testing.T, cpuDuration time.Duration) string {
	pxe := servePXEProfiles(t, map[string]string{"/fast.toml": fmt.Sprintf(`
name = "fast-heartbeat"
version = "1"
[heartbeat]
interval = "%v"
missed = %d
[cpu]
duration = "%v"
`, testHeartbeatInterval, testHeartbeatMissed, cpuDuration)})
	return pxe + "/fast.toml"
}

// intelMachine is a fake machine with a coretemp hwmon chip, an ACPI thermal
// zone, two CPUs with cpufreq and readable MSRs, and no kernel lockdown. It
// boots the fast-Heartbeat Profile with the given CPU duration.
func intelMachine(t *testing.T, c *Collector, cpuDuration time.Duration) *Machine {
	m := NewMachine(t)
	m.SetCmdline("BOOT_IMAGE=/vmlinuz report_url=" + c.URL + " profile=" + fastHeartbeatProfile(t, cpuDuration))
	m.AddHwmonTemp("hwmon0", "acpitz", "temp1", "", 27800)
	m.AddHwmonTemp("hwmon1", "coretemp", "temp1", "Package id 0", 45000)
	m.AddHwmonTemp("hwmon1", "coretemp", "temp2", "Core 0", 43000)
	m.SetCPUFreqKHz(0, 2400000)
	m.SetCPUFreqKHz(1, 3100000)
	m.SetLockdown("[none] integrity confidentiality")
	m.SetMSR(0, msrThermStatus, 0)
	m.SetMSR(1, msrThermStatus, 0)
	return m
}

// IA32_THERM_STATUS, IA32_PACKAGE_THERM_STATUS and their bits (Intel SDM
// vol. 4). The package register has the same layout for these bits.
const (
	msrThermStatus        = 0x19c
	msrPackageThermStatus = 0x1b1
	thermStatusThermal    = 1 << 0
	thermStatusThermalLog = 1 << 1 // sticky: set since last cleared
	thermStatusPROCHOT    = 1 << 2
	thermStatusPROCHOTLog = 1 << 3 // sticky
	thermStatusPowerLimit = 1 << 10
)

func TestHeartbeatsCarryTelemetryAndProgress(t *testing.T) {
	collector := StartCollector(t)
	machine := intelMachine(t, collector, time.Minute)
	machine.InstallTool("stress-ng", StandInStressNGPassAfter(time.Second))

	res := machine.RunController(runTimeout)

	if res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	reports := collector.OnlyRun(t)
	if reports[0].Kind != "started" || reports[len(reports)-1].Kind != "final" {
		t.Fatalf("Report kinds %v, want started, heartbeat..., final", kinds(reports))
	}
	heartbeats := reports[1 : len(reports)-1]
	if len(heartbeats) < 2 {
		t.Fatalf("got %d Heartbeats during a 1 s tool run at a %v interval, want several; kinds %v", len(heartbeats), testHeartbeatInterval, kinds(reports))
	}
	for _, hb := range heartbeats {
		if hb.Kind != "heartbeat" {
			t.Fatalf("Report kinds %v, want started, heartbeat..., final", kinds(reports))
		}
	}

	hb := heartbeats[0]
	temps := hb.List(t, "telemetry.temperatures")
	if len(temps) != 3 {
		t.Fatalf("telemetry.temperatures = %v, want the 3 hwmon sensors", temps)
	}
	assertContainsTemp(t, temps, "coretemp", "Package id 0", 45.0)
	assertContainsTemp(t, temps, "coretemp", "Core 0", 43.0)
	assertContainsTemp(t, temps, "acpitz", "", 27.8)

	freqs := hb.List(t, "telemetry.frequencies")
	if len(freqs) != 2 {
		t.Fatalf("telemetry.frequencies = %v, want one per CPU", freqs)
	}
	if f := freqs[0].(map[string]any); f["cpu"] != 0.0 || f["mhz"] != 2400.0 {
		t.Errorf("frequencies[0] = %v, want cpu 0 at 2400 MHz", f)
	}
	if f := freqs[1].(map[string]any); f["cpu"] != 1.0 || f["mhz"] != 3100.0 {
		t.Errorf("frequencies[1] = %v, want cpu 1 at 3100 MHz", f)
	}

	for _, flag := range []string{"thermal", "prochot", "power_limit"} {
		if got := hb.Get(t, "telemetry.throttle."+flag); got != "inactive" {
			t.Errorf("telemetry.throttle.%s = %v, want inactive", flag, got)
		}
	}

	if got := hb.Get(t, "progress.test"); got != "cpu" {
		t.Errorf("progress.test = %v, want cpu", got)
	}
	last := heartbeats[len(heartbeats)-1]
	if first, last := hb.Get(t, "progress.elapsed_seconds").(float64), last.Get(t, "progress.elapsed_seconds").(float64); !(last > first) {
		t.Errorf("progress.elapsed_seconds went %v -> %v across Heartbeats, want it to grow", first, last)
	}
}

func assertContainsTemp(t *testing.T, temps []any, chip, label string, celsius float64) {
	t.Helper()
	for _, x := range temps {
		m := x.(map[string]any)
		if m["chip"] == chip && (m["label"] == label || (label == "" && m["label"] == nil)) {
			if m["celsius"] != celsius {
				t.Errorf("%s %q: %v °C, want %v", chip, label, m["celsius"], celsius)
			}
			return
		}
	}
	t.Errorf("no temperature for %s %q in %v", chip, label, temps)
}

func kinds(reports []Report) []string {
	var k []string
	for _, r := range reports {
		k = append(k, r.Kind)
	}
	return k
}

func TestThrottleFlagsAreUnknownUnderLockdownButTemperaturesRemain(t *testing.T) {
	collector := StartCollector(t)
	machine := intelMachine(t, collector, time.Minute)
	machine.SetLockdown("none [integrity] confidentiality")
	// The fake msr device would answer, as a real one would not under
	// lockdown: the flags must still not be guessed from it.
	machine.SetMSR(0, msrThermStatus, thermStatusThermal)
	machine.InstallTool("stress-ng", StandInStressNGPassAfter(500*time.Millisecond))

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}

	hb := firstHeartbeat(t, collector.OnlyRun(t))
	for _, flag := range []string{"thermal", "prochot", "power_limit"} {
		if got := hb.Get(t, "telemetry.throttle."+flag); got != "unknown" {
			t.Errorf("telemetry.throttle.%s = %v under lockdown, want unknown", flag, got)
		}
	}
	if len(hb.List(t, "telemetry.temperatures")) != 3 {
		t.Errorf("telemetry.temperatures = %v under lockdown, want the hwmon sensors still reported", hb.Get(t, "telemetry.temperatures"))
	}
}

func TestActiveThrottleFlagsAreReported(t *testing.T) {
	collector := StartCollector(t)
	machine := intelMachine(t, collector, time.Minute)
	machine.SetMSR(1, msrThermStatus, thermStatusThermal|thermStatusPowerLimit)
	machine.InstallTool("stress-ng", StandInStressNGPassAfter(500*time.Millisecond))

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}

	hb := firstHeartbeat(t, collector.OnlyRun(t))
	want := map[string]string{"thermal": "active", "prochot": "inactive", "power_limit": "active"}
	for flag, w := range want {
		if got := hb.Get(t, "telemetry.throttle."+flag); got != w {
			t.Errorf("telemetry.throttle.%s = %v, want %s", flag, got, w)
		}
	}
}

func firstHeartbeat(t *testing.T, reports []Report) Report {
	t.Helper()
	for _, r := range reports {
		if r.Kind == "heartbeat" {
			return r
		}
	}
	t.Fatalf("no Heartbeat among Reports %v", kinds(reports))
	return Report{}
}

func TestControllerKilledMidRunEndsAsABORTAtCollector(t *testing.T) {
	collector := StartCollector(t)
	machine := intelMachine(t, collector, time.Minute)
	machine.InstallTool("stress-ng", StandInStressNGHang())

	controller := machine.StartController(runTimeout)
	runID := collector.WaitForReport(t, "heartbeat", 10*time.Second).RunID
	controller.Kill()

	verdict := collector.WaitForReport(t, "timeout", 10*testHeartbeatTimeout)
	if verdict.RunID != runID {
		t.Fatalf("timeout recorded for Run %q, want the killed Run %q", verdict.RunID, runID)
	}
	if verdict.Verdict != "ABORT" {
		t.Errorf("Collector recorded Verdict %q for the killed Run, want ABORT", verdict.Verdict)
	}
	reports := collector.OnlyRun(t)
	if k := kinds(reports); k[len(k)-1] != "timeout" {
		t.Errorf("Report kinds %v, want the Collector's timeout record last", k)
	}
	for _, r := range reports {
		if r.Kind == "final" {
			t.Errorf("killed Run has a final Report: %s", r.File)
		}
	}
}

func TestCollectorDoesNotTimeOutARunThatKeepsHeartbeating(t *testing.T) {
	collector := StartCollector(t)
	machine := intelMachine(t, collector, time.Minute)
	// The tool runs for several missed-Heartbeat timeouts.
	machine.InstallTool("stress-ng", StandInStressNGPassAfter(3*testHeartbeatTimeout))

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}
	time.Sleep(2 * testHeartbeatTimeout) // let any wrongly armed timeout fire

	reports := collector.OnlyRun(t)
	if k := kinds(reports); k[len(k)-1] != "final" {
		t.Fatalf("Report kinds %v, want final last and no timeout", k)
	}
	if got := reports[len(reports)-1].Verdict; got != "PASS" {
		t.Errorf("final Verdict %q, want PASS", got)
	}
}

func TestHangingToolEndsAsABORTAtCollector(t *testing.T) {
	collector := StartCollector(t)
	machine := intelMachine(t, collector, time.Second)
	machine.InstallTool("stress-ng", StandInStressNGHang())

	res := machine.RunController(runTimeout)

	if res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0 (Run reached a Verdict); output:\n%s", res.ExitCode, res.Output)
	}
	if got := collector.RunVerdict(t, collector.OnlyRun(t)); got != "ABORT" {
		t.Errorf("Collector's Verdict for a Run whose tool hung: %q, want ABORT; kinds %v", got, kinds(collector.OnlyRun(t)))
	}
}

func TestCollectorTimesOutARunWhoseStartedReportWasLost(t *testing.T) {
	addr := UnusedAddress(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=http://" + addr + " profile=" + fastHeartbeatProfile(t, time.Minute))
	machine.InstallTool("stress-ng", StandInStressNGHang())

	// The Collector is down while the controller gives up on started.
	controller := machine.StartController(runTimeout, "-report-retry-window", "200ms", "-report-retry-backoff", "50ms")
	time.Sleep(time.Second)
	collector := StartCollector(t, OnAddress(addr))
	runID := collector.WaitForReport(t, "heartbeat", 10*time.Second).RunID
	controller.Kill()

	timeout := collector.WaitForReport(t, "timeout", 10*testHeartbeatTimeout)
	if timeout.RunID != runID {
		t.Fatalf("timeout recorded for Run %q, want the killed Run %q", timeout.RunID, runID)
	}
	if timeout.Verdict != "ABORT" {
		t.Errorf("Collector recorded Verdict %q, want ABORT", timeout.Verdict)
	}
	// The Run's own Heartbeat settings, carried in each Heartbeat.
	if got := timeout.Get(t, "timeout_seconds"); got != testHeartbeatTimeout.Seconds() {
		t.Errorf("timeout_seconds = %v, want the Run's missed-Heartbeat timeout %v", got, testHeartbeatTimeout.Seconds())
	}
	for _, r := range collector.OnlyRun(t) {
		if r.Kind == "started" {
			t.Errorf("Collector holds a started Report the controller gave up on: %s", r.File)
		}
	}
}
