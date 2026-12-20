package testpoint

import (
	"testing"
)

// ECC error counters come from EDAC. The Run reads them when its tests start
// and when they end; errors counted in between happened during the Run. The
// fixtures below make errors "happen" by having the stress-ng stand-in change
// the counters while it runs.

func TestNoCorrectedECCErrorsGivesPASS(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetEDAC(0, EDAC{})
	machine.InstallTool("stress-ng", StandInStressNGPass())

	final := runToFinal(t, machine, collector, "quick")

	if final.Verdict != "PASS" {
		t.Errorf("final Verdict %q, want PASS", final.Verdict)
	}
	assertJSON(t, final, "ecc", map[string]any{
		"exposed":                true,
		"corrected":              0.0,
		"uncorrected":            0.0,
		"corrected_before_run":   0.0,
		"uncorrected_before_run": 0.0,
		"corrected_threshold":    0.0,
	})
}

func TestCorrectedECCErrorAboveTheDefaultThresholdGivesFAIL(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetEDAC(0, EDAC{})
	machine.InstallTool("stress-ng", machine.SetEDACScript(0, EDAC{Corrected: 1})+StandInStressNGPass())

	final := runToFinal(t, machine, collector, "quick")

	if final.Verdict != "FAIL" {
		t.Errorf("final Verdict %q, want FAIL", final.Verdict)
	}
	assertJSON(t, final, "ecc.corrected", 1.0)
	assertJSON(t, final, "ecc.corrected_threshold", 0.0)
}

func TestCorrectedECCErrorWithinARaisedThresholdGivesPASS(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetEDAC(0, EDAC{})
	machine.InstallTool("stress-ng", machine.SetEDACScript(0, EDAC{Corrected: 1})+StandInStressNGPass())

	final := runToFinal(t, machine, collector, ramProfile(t, `
[ecc]
corrected_threshold = 1
`))

	if final.Verdict != "PASS" {
		t.Errorf("final Verdict %q, want PASS", final.Verdict)
	}
	assertJSON(t, final, "ecc.corrected", 1.0)
	assertJSON(t, final, "ecc.corrected_threshold", 1.0)
}

func TestUncorrectedECCErrorGivesFAIL(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetEDAC(0, EDAC{})
	machine.InstallTool("stress-ng", machine.SetEDACScript(0, EDAC{Uncorrected: 1})+StandInStressNGPass())

	// Even a threshold that tolerates corrected errors does not tolerate an
	// uncorrected one.
	final := runToFinal(t, machine, collector, ramProfile(t, `
[ecc]
corrected_threshold = 100
`))

	if final.Verdict != "FAIL" {
		t.Errorf("final Verdict %q, want FAIL", final.Verdict)
	}
	assertJSON(t, final, "ecc.uncorrected", 1.0)
}

func TestUncorrectedECCErrorFromBeforeTheRunGivesFAIL(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetEDAC(0, EDAC{Uncorrected: 1})
	machine.InstallTool("stress-ng", StandInStressNGPass())

	final := runToFinal(t, machine, collector, "quick")

	if final.Verdict != "FAIL" {
		t.Errorf("final Verdict %q, want FAIL", final.Verdict)
	}
	assertJSON(t, final, "ecc.uncorrected_before_run", 1.0)
	assertJSON(t, final, "ecc.uncorrected", 0.0)
}

func TestCorrectedECCErrorsFromBeforeTheRunAreReportedButNotCountedAgainstIt(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetEDAC(0, EDAC{Corrected: 3})
	machine.InstallTool("stress-ng", StandInStressNGPass())

	final := runToFinal(t, machine, collector, "quick")

	if final.Verdict != "PASS" {
		t.Errorf("final Verdict %q, want PASS", final.Verdict)
	}
	assertJSON(t, final, "ecc.corrected_before_run", 3.0)
	assertJSON(t, final, "ecc.corrected", 0.0)
}

func TestECCCountersAreSummedAcrossMemoryControllers(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetEDAC(0, EDAC{})
	machine.SetEDAC(1, EDAC{})
	machine.InstallTool("stress-ng",
		machine.SetEDACScript(0, EDAC{Corrected: 2})+machine.SetEDACScript(1, EDAC{Corrected: 1})+StandInStressNGPass())

	final := runToFinal(t, machine, collector, ramProfile(t, `
[ecc]
corrected_threshold = 5
`))

	if final.Verdict != "PASS" {
		t.Errorf("final Verdict %q, want PASS", final.Verdict)
	}
	assertJSON(t, final, "ecc.corrected", 3.0)
}

func TestMachineWithoutEDACReportsECCAsNotExposed(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.InstallTool("stress-ng", StandInStressNGPass())

	final := runToFinal(t, machine, collector, "quick")

	if final.Verdict != "PASS" {
		t.Errorf("final Verdict %q, want PASS", final.Verdict)
	}
	// No EDAC is not the same as no errors: there are no counts to report.
	assertJSON(t, final, "ecc", map[string]any{"exposed": false})
}
