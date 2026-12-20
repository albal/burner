package testpoint

import (
	"encoding/binary"
	"fmt"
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

// SetLockdown writes /sys/kernel/security/lockdown; the bracketed mode is the
// active one, e.g. "none [integrity] confidentiality".
func (m *Machine) SetLockdown(modes string) {
	m.t.Helper()
	m.WriteFile("/sys/kernel/security/lockdown", modes+"\n")
}

// SetMSR makes /dev/cpu/<cpu>/msr return value (little-endian, 8 bytes) when
// read at offset reg, as the msr driver does.
func (m *Machine) SetMSR(cpu int, reg int64, value uint64) {
	m.t.Helper()
	b := make([]byte, reg+8)
	binary.LittleEndian.PutUint64(b[reg:], value)
	m.WriteFile(fmt.Sprintf("/dev/cpu/%d/msr", cpu), string(b))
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
