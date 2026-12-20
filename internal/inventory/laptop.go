package inventory

import (
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/albal/burner/internal/sysroot"
)

// laptopChassisTypes are the SMBIOS chassis types (DSP0134) of portable,
// battery-powered machines: Portable, Laptop, Notebook, Sub Notebook,
// Tablet, Convertible and Detachable.
var laptopChassisTypes = map[int]bool{8: true, 9: true, 10: true, 14: true, 30: true, 31: true, 32: true}

// DetectLaptop says whether the machine is a laptop, returning what
// identified it as one (e.g. "chassis type 10", "battery BAT0"), or nil if
// nothing did. A machine is a laptop if its SMBIOS chassis type is a
// portable one, or if it has a present system battery: power_supply type
// Battery, present not 0 and scope not Device (Device-scope batteries are
// peripherals such as wireless mice).
func DetectLaptop(root sysroot.Root) []string {
	var by []string
	if ct, err := strconv.Atoi(dmiField(root, "chassis_type")); err == nil && laptopChassisTypes[ct] {
		by = append(by, fmt.Sprintf("chassis type %d", ct))
	}
	supplies, _ := root.Glob("/sys/class/power_supply/*")
	for _, dir := range supplies {
		attr := func(name string) string {
			data, err := root.ReadFile(path.Join(dir, name))
			if err != nil {
				return ""
			}
			return strings.TrimSpace(string(data))
		}
		// A battery without a present attribute is present.
		if attr("type") == "Battery" && attr("present") != "0" && attr("scope") != "Device" {
			by = append(by, "battery "+path.Base(dir))
		}
	}
	return by
}

// OnlineCPUs counts the online CPUs in /sys/devices/system/cpu/online (a
// range list such as "0-3,6,8-11"), or returns 0 if it cannot be read.
func OnlineCPUs(root sysroot.Root) int {
	data, err := root.ReadFile("/sys/devices/system/cpu/online")
	if err != nil {
		return 0
	}
	n := 0
	for _, r := range strings.Split(strings.TrimSpace(string(data)), ",") {
		lo, hi, isRange := strings.Cut(r, "-")
		a, err := strconv.Atoi(lo)
		if err != nil {
			return 0
		}
		b := a
		if isRange {
			if b, err = strconv.Atoi(hi); err != nil || b < a {
				return 0
			}
		}
		n += b - a + 1
	}
	return n
}
