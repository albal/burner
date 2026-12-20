package testpoint

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Fake-machine fixtures in the formats real Linux exposes them.

// AddHwmonTemp adds a hwmon temperature sensor: /sys/class/hwmon/<hwmon>/name
// holds the chip name, <sensor>_input the reading in millidegrees Celsius and
// <sensor>_label (if label is not empty) the sensor's label.
func (m *Machine) AddHwmonTemp(hwmon, chip, sensor, label string, millidegrees int) {
	m.t.Helper()
	dir := "/sys/class/hwmon/" + hwmon + "/"
	m.WriteFile(dir+"name", chip+"\n")
	m.WriteFile(dir+sensor+"_input", fmt.Sprintf("%d\n", millidegrees))
	if label != "" {
		m.WriteFile(dir+sensor+"_label", label+"\n")
	}
}

// SetCPUFreqKHz sets a CPU's current frequency as cpufreq reports it, in kHz.
func (m *Machine) SetCPUFreqKHz(cpu, khz int) {
	m.t.Helper()
	m.WriteFile(fmt.Sprintf("/sys/devices/system/cpu/cpu%d/cpufreq/scaling_cur_freq", cpu), fmt.Sprintf("%d\n", khz))
}

// SetOnlineCPUs writes /sys/devices/system/cpu/online, the kernel's range
// list of online CPUs, e.g. "0-7" or "0-3,6".
func (m *Machine) SetOnlineCPUs(list string) {
	m.t.Helper()
	m.WriteFile("/sys/devices/system/cpu/online", list+"\n")
}

// AddPowerSupply adds a power supply under /sys/class/power_supply/<name>:
// type is e.g. "Battery" or "Mains"; scope ("System", "Device") is written
// only if not empty, as drivers that do not set it leave it out.
func (m *Machine) AddPowerSupply(name, typ, scope string) {
	m.t.Helper()
	dir := "/sys/class/power_supply/" + name + "/"
	m.WriteFile(dir+"type", typ+"\n")
	m.WriteFile(dir+"present", "1\n")
	if scope != "" {
		m.WriteFile(dir+"scope", scope+"\n")
	}
}

// SetLockdown writes /sys/kernel/security/lockdown; the bracketed mode is the
// active one, e.g. "none [integrity] confidentiality".
func (m *Machine) SetLockdown(modes string) {
	m.t.Helper()
	m.WriteFile("/sys/kernel/security/lockdown", modes+"\n")
}

// SetMSR makes /dev/cpu/<cpu>/msr return value (little-endian, 8 bytes) when
// read at offset reg, as the msr driver does. Other registers already set on
// that CPU keep their values.
func (m *Machine) SetMSR(cpu int, reg int64, value uint64) {
	m.t.Helper()
	path := fmt.Sprintf("/dev/cpu/%d/msr", cpu)
	b, _ := os.ReadFile(filepath.Join(m.Root, filepath.FromSlash(path)))
	if int64(len(b)) < reg+8 {
		b = append(b, make([]byte, reg+8-int64(len(b)))...)
	}
	binary.LittleEndian.PutUint64(b[reg:], value)
	m.WriteFile(path, string(b))
}

// SetThrottleCounts writes a CPU's kernel thermal throttle event counters,
// /sys/devices/system/cpu/cpu<N>/thermal_throttle/core_throttle_count and
// package_throttle_count, as Linux exposes them on Intel CPUs.
func (m *Machine) SetThrottleCounts(cpu, core, pkg int) {
	m.t.Helper()
	dir := fmt.Sprintf("/sys/devices/system/cpu/cpu%d/thermal_throttle/", cpu)
	m.WriteFile(dir+"core_throttle_count", fmt.Sprintf("%d\n", core))
	m.WriteFile(dir+"package_throttle_count", fmt.Sprintf("%d\n", pkg))
}

// Get returns the value at a dotted path in the Report, e.g.
// "telemetry.throttle.thermal", or nil if it is absent.
func (r Report) Get(t *testing.T, path string) any {
	t.Helper()
	var v any = r.Fields
	for _, key := range strings.Split(path, ".") {
		obj, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = obj[key]
	}
	return v
}

// List returns the array at a dotted path, failing the test if it is not one.
func (r Report) List(t *testing.T, path string) []any {
	t.Helper()
	l, ok := r.Get(t, path).([]any)
	if !ok {
		t.Fatalf("%s: %s is %v, want an array", r.File, path, r.Get(t, path))
	}
	return l
}
