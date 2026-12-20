// Package telemetry reads the machine's temperatures (hwmon), CPU frequencies
// (cpufreq) and throttle flags (IA32_THERM_STATUS via /dev/cpu/N/msr).
//
// Under kernel lockdown the msr driver refuses access, so throttle flags are
// reported as unknown; hwmon temperatures are unaffected.
package telemetry

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/albal/burner/internal/report"
	"github.com/albal/burner/internal/sysroot"
)

// Read takes a telemetry snapshot. Sensors that cannot be read are left out;
// throttle flags that cannot be read are unknown.
func Read(root sysroot.Root) report.Telemetry {
	return report.Telemetry{
		Temperatures: temperatures(root),
		Frequencies:  frequencies(root),
		Throttle:     throttle(root),
	}
}

func readTrimmed(root sysroot.Root, path string) (string, bool) {
	b, err := root.ReadFile(path)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(b)), true
}

var tempInput = regexp.MustCompile(`^(temp\d+)_input$`)

// temperatures reads /sys/class/hwmon/hwmon*/temp*_input (millidegrees C).
func temperatures(root sysroot.Root) []report.Temperature {
	temps := []report.Temperature{}
	chips, _ := filepath.Glob(filepath.Join(string(root), "sys/class/hwmon/hwmon*"))
	sort.Strings(chips)
	for _, chipDir := range chips {
		dir := "/sys/class/hwmon/" + filepath.Base(chipDir) + "/"
		chip, _ := readTrimmed(root, dir+"name")
		inputs, _ := filepath.Glob(filepath.Join(chipDir, "temp*_input"))
		sort.Slice(inputs, func(i, j int) bool { return natLess(inputs[i], inputs[j]) })
		for _, in := range inputs {
			sensor := tempInput.FindStringSubmatch(filepath.Base(in))
			if sensor == nil {
				continue
			}
			raw, ok := readTrimmed(root, dir+filepath.Base(in))
			milli, err := strconv.Atoi(raw)
			if !ok || err != nil {
				continue // sensor present but unreadable right now
			}
			label, _ := readTrimmed(root, dir+sensor[1]+"_label")
			temps = append(temps, report.Temperature{Chip: chip, Sensor: sensor[1], Label: label, Celsius: float64(milli) / 1000})
		}
	}
	return temps
}

var cpuDir = regexp.MustCompile(`^cpu(\d+)$`)

// frequencies reads /sys/devices/system/cpu/cpuN/cpufreq/scaling_cur_freq (kHz).
func frequencies(root sysroot.Root) []report.Frequency {
	freqs := []report.Frequency{}
	for _, cpu := range cpus(root, "sys/devices/system/cpu/cpu*", cpuDir) {
		raw, ok := readTrimmed(root, fmt.Sprintf("/sys/devices/system/cpu/cpu%d/cpufreq/scaling_cur_freq", cpu))
		khz, err := strconv.Atoi(raw)
		if !ok || err != nil {
			continue
		}
		freqs = append(freqs, report.Frequency{CPU: cpu, MHz: float64(khz) / 1000})
	}
	return freqs
}

// cpus lists the CPU numbers of paths matching glob (under root) whose base
// name matches pattern, in ascending order.
func cpus(root sysroot.Root, glob string, pattern *regexp.Regexp) []int {
	paths, _ := filepath.Glob(filepath.Join(string(root), glob))
	var ns []int
	for _, p := range paths {
		if m := pattern.FindStringSubmatch(filepath.Base(p)); m != nil {
			n, _ := strconv.Atoi(m[1])
			ns = append(ns, n)
		}
	}
	sort.Ints(ns)
	return ns
}

// IA32_THERM_STATUS (Intel SDM vol. 4) and the current-status bits reported.
const (
	msrThermStatus     = 0x19c
	bitThermal         = 1 << 0
	bitPROCHOT         = 1 << 2
	bitPowerLimitation = 1 << 10
)

var digits = regexp.MustCompile(`^(\d+)$`)

// throttle reads IA32_THERM_STATUS on every CPU through the msr driver.
func throttle(root sysroot.Root) report.Throttle {
	unknown := func(reason string) report.Throttle {
		return report.Throttle{Thermal: report.FlagUnknown, PROCHOT: report.FlagUnknown, PowerLimit: report.FlagUnknown, UnknownReason: reason}
	}
	if mode, ok := LockdownMode(root); ok && mode != "none" {
		return unknown("kernel lockdown (" + mode + ") blocks MSR access")
	}
	var combined uint64
	read := 0
	for _, cpu := range cpus(root, "dev/cpu/*", digits) {
		v, err := readMSR(root, cpu, msrThermStatus)
		if err != nil {
			continue
		}
		combined |= v
		read++
	}
	if read == 0 {
		return unknown("IA32_THERM_STATUS not readable through /dev/cpu/*/msr")
	}
	flag := func(bit uint64) report.FlagState {
		if combined&bit != 0 {
			return report.FlagActive
		}
		return report.FlagInactive
	}
	return report.Throttle{Thermal: flag(bitThermal), PROCHOT: flag(bitPROCHOT), PowerLimit: flag(bitPowerLimitation)}
}

func readMSR(root sysroot.Root, cpu int, reg int64) (uint64, error) {
	f, err := os.Open(filepath.Join(string(root), "dev/cpu", strconv.Itoa(cpu), "msr"))
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var b [8]byte
	if _, err := f.ReadAt(b[:], reg); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(b[:]), nil
}

// LockdownMode returns the active kernel lockdown mode ("none", "integrity"
// or "confidentiality") from /sys/kernel/security/lockdown, where the active
// mode is the bracketed one. ok is false if the file is absent or unparsable.
func LockdownMode(root sysroot.Root) (mode string, ok bool) {
	s, ok := readTrimmed(root, "/sys/kernel/security/lockdown")
	if !ok {
		return "", false
	}
	for _, w := range strings.Fields(s) {
		if strings.HasPrefix(w, "[") && strings.HasSuffix(w, "]") {
			return strings.Trim(w, "[]"), true
		}
	}
	return "", false
}

// natLess orders "temp2_input" before "temp10_input".
func natLess(a, b string) bool {
	na, nb := trailingNum(a), trailingNum(b)
	if na != nb {
		return na < nb
	}
	return a < b
}

var tempNum = regexp.MustCompile(`temp(\d+)_input$`)

func trailingNum(s string) int {
	if m := tempNum.FindStringSubmatch(s); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}
