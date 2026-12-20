// Package edac reads the machine's ECC memory error counters from Linux EDAC
// (/sys/devices/system/edac/mc/mc*/).
package edac

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/albal/burner/internal/sysroot"
)

// Counts are ECC error counts summed over every EDAC memory controller,
// cumulative since boot (or since the counters were last reset).
type Counts struct {
	Corrected   int
	Uncorrected int
}

// Read sums the corrected (ce_count) and uncorrected (ue_count) error
// counters of every memory controller. exposed is false if the machine has no
// EDAC memory controller (non-ECC RAM, ECC disabled in firmware, or no EDAC
// driver): that means the counts are unknown, not zero.
//
// Per-controller totals already include the per-DIMM and "noinfo" counters,
// so those are not added again.
func Read(root sysroot.Root) (c Counts, exposed bool, err error) {
	mcs, err := root.Glob("/sys/devices/system/edac/mc/mc[0-9]*")
	if err != nil {
		return Counts{}, false, err
	}
	if len(mcs) == 0 {
		return Counts{}, false, nil
	}
	for _, mc := range mcs {
		ce, err := readCounter(root, mc+"/ce_count")
		if err != nil {
			return Counts{}, true, err
		}
		ue, err := readCounter(root, mc+"/ue_count")
		if err != nil {
			return Counts{}, true, err
		}
		c.Corrected += ce
		c.Uncorrected += ue
	}
	return c, true, nil
}

func readCounter(root sysroot.Root, path string) (int, error) {
	data, err := root.ReadFile(path)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return 0, fmt.Errorf("%s: %w", path, err)
	}
	return n, nil
}
