package controller

import (
	"cmp"
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/albal/burner/internal/inventory"
	"github.com/albal/burner/internal/profile"
	"github.com/albal/burner/internal/report"
	"github.com/albal/burner/internal/sysroot"
)

// heavyWorkloads are the workloads that draw the most power and heat (AVX
// and wider SIMD): on a laptop they follow the Profile's laptop rule.
var heavyWorkloads = map[profile.Workload]bool{profile.FPSIMD: true}

// rampUpPercents are the steps of a stepped ramp-up, as shares of the online
// CPUs loaded, before full load.
var rampUpPercents = []int{25, 50, 75}

// laptopSafety applies the laptop safety rules (PRD §4.5) before the tests
// run. On a machine identified as a laptop it records them in final and,
// for a Profile with heavy workloads:
//
//   - ramp-up (the default): returns the instance counts the heavy workloads
//     step through before full load;
//   - full: returns no steps;
//   - abort: ends the Run as ABORT and returns ok false: no test runs.
//
// When someone is at the machine (attended: a technician Profile, or a Run
// with no report_url=) it also shows a warning on screen before any test.
func laptopSafety(root sysroot.Root, p profile.Profile, attended bool, final *report.Final, screen *progressScreen, logf func(string, ...any)) (rampUp []int, ok bool) {
	by := inventory.DetectLaptop(root)
	if len(by) == 0 {
		return nil, true
	}
	rule := p.Laptop.HeavyWorkloads
	machine := fmt.Sprintf("laptop (%s)", strings.Join(by, ", "))
	logf("%s: heavy workloads rule %s", machine, rule)
	final.LaptopSafety = &report.LaptopSafety{DetectedBy: by, HeavyWorkloads: string(rule)}
	heavy := slices.ContainsFunc(p.CPU.Workloads, func(w profile.Workload) bool { return heavyWorkloads[w] })
	if !heavy {
		return nil, true
	}
	switch rule {
	case profile.AbortOnLaptop:
		final.Verdict = report.ABORT
		final.AbortReason = machine + ": the Profile does not run heavy workloads on laptops"
		logf("%s", final.AbortReason)
		return nil, false
	case profile.RampUp:
		rampUp = rampUpSteps(root)
		final.LaptopSafety.RampUpInstances = rampUp
	}
	if attended {
		how := "run at full load: the Profile switched the ramp-up off"
		if rampUp != nil {
			how = "ramp up in steps"
		}
		screen.warning(machine+": heavy (AVX) workloads will "+how+".",
			"Keep it on AC power, on a hard surface, with its vents clear.")
	}
	return rampUp, true
}

// rampUpSteps returns the instance counts of a stepped ramp-up on this
// machine: rampUpPercents of its online CPUs, at least one each.
func rampUpSteps(root sysroot.Root) []int {
	cpus := cmp.Or(inventory.OnlineCPUs(root), runtime.NumCPU())
	steps := make([]int, len(rampUpPercents))
	for i, pct := range rampUpPercents {
		steps[i] = max(1, (cpus*pct+99)/100)
	}
	return steps
}
