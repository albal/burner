package controller

import (
	"fmt"

	"github.com/albal/burner/internal/edac"
	"github.com/albal/burner/internal/profile"
	"github.com/albal/burner/internal/report"
	"github.com/albal/burner/internal/sysroot"
)

// eccWatch counts the ECC errors EDAC records while a Run's tests run, by
// comparing the counters at the start and the end.
type eccWatch struct {
	root    sysroot.Root
	logf    func(string, ...any)
	start   edac.Counts
	exposed bool
	err     error
}

// startECCWatch reads the ECC error counters as the tests start.
func startECCWatch(root sysroot.Root, logf func(string, ...any)) *eccWatch {
	w := &eccWatch{root: root, logf: logf}
	w.start, w.exposed, w.err = edac.Read(root)
	switch {
	case w.err != nil:
		logf("reading ECC error counters: %v", w.err)
	case !w.exposed:
		logf("ECC error counters are not exposed (no EDAC memory controller)")
	default:
		logf("ECC errors before the Run: %d corrected, %d uncorrected", w.start.Corrected, w.start.Uncorrected)
	}
	return w
}

// finish reads the counters again as the tests end, records the ECC counts
// in final and reports whether they make the Verdict FAIL: any uncorrected
// error, or more corrected errors during the Run than the Profile's
// threshold.
func (w *eccWatch) finish(rule profile.ECC, final *report.Final) (failed bool) {
	end, exposed, err := edac.Read(w.root)
	if w.err == nil {
		w.err = err
	}
	final.ECC = &report.ECC{}
	if w.err != nil {
		w.logf("reading ECC error counters: %v", w.err)
		final.Warnings = append(final.Warnings, fmt.Sprintf("ECC error counters could not be read: %v", w.err))
		return false
	}
	if !w.exposed || !exposed {
		return false
	}
	c := &report.ECCCounts{
		// A counter that went down was reset during the Run; count from zero.
		Corrected:            delta(w.start.Corrected, end.Corrected),
		Uncorrected:          delta(w.start.Uncorrected, end.Uncorrected),
		CorrectedBeforeRun:   w.start.Corrected,
		UncorrectedBeforeRun: w.start.Uncorrected,
		CorrectedThreshold:   rule.CorrectedThreshold,
	}
	final.ECC = &report.ECC{Exposed: true, ECCCounts: c}
	w.logf("ECC errors during the Run: %d corrected (threshold %d), %d uncorrected", c.Corrected, c.CorrectedThreshold, c.Uncorrected)
	return c.Uncorrected > 0 || c.UncorrectedBeforeRun > 0 || c.Corrected > c.CorrectedThreshold
}

func delta(start, end int) int {
	if end < start {
		return end
	}
	return end - start
}
