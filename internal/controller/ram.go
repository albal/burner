package controller

import (
	"context"
	"fmt"
	"time"

	"github.com/albal/burner/internal/profile"
	"github.com/albal/burner/internal/ramtest"
	"github.com/albal/burner/internal/report"
)

// memtesterMaxPerGiB is the longest one memtester loop may take per GiB
// tested before it counts as hung. A loop typically takes a few minutes per
// GiB.
const memtesterMaxPerGiB = 30 * time.Minute

// verifyRAM runs RAM verification (ADR-0002) over the Profile's
// share of free RAM and adds what it found to the final Report. It returns an
// error when RAM verification could not complete.
func (run *runState) verifyRAM(tests *testRunner, r profile.RAM) error {
	logf := run.logf
	freeMB, err := ramtest.FreeMB(run.root)
	if err != nil {
		return fmt.Errorf("reading free RAM: %w", err)
	}
	mb := freeMB * r.FreePercent / 100
	run.final.RAM = &report.RAM{TestedMB: mb}
	logf("testing %d MiB of RAM (%d%% of %d MiB free)", mb, r.FreePercent, freeMB)

	if d := r.Stressapptest.Duration; d > 0 {
		var o ramtest.Outcome
		err := tests.run(report.RAMVerification, "stressapptest", d, d, func(ctx context.Context) (err error) {
			o, err = ramtest.Stressapptest(ctx, mb, d)
			return err
		})
		if err != nil {
			logf("%s", o.Output)
			return err
		}
		run.recordFindings("stressapptest", o.Mismatches, o.FirstFailure, o.Output)
	}
	if loops := r.MemtesterLoops; loops > 0 {
		var o ramtest.Outcome
		// How long memtester takes depends on the machine; allow a generous
		// memtesterMaxPerGiB per GiB per loop before calling it hung.
		limit := time.Duration(loops) * time.Duration(max(mb/1024, 1)) * memtesterMaxPerGiB
		err := tests.run(report.RAMVerification, "memtester", 0, limit, func(ctx context.Context) (err error) {
			o, err = ramtest.Memtester(ctx, mb, loops)
			return err
		})
		if err != nil {
			logf("%s", o.Output)
			return err
		}
		run.recordFindings("memtester", o.Mismatches, o.FirstFailure, o.Output)
	}
	return nil
}
