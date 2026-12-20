package controller

import (
	"context"
	"fmt"

	"github.com/albal/burner/internal/profile"
	"github.com/albal/burner/internal/ramtest"
	"github.com/albal/burner/internal/report"
	"github.com/albal/burner/internal/sysroot"
)

// verifyRAM runs the RAM verification stage (ADR-0002) over the Profile's
// share of free RAM and adds what it found to final. It returns an error when
// the stage could not complete.
func verifyRAM(ctx context.Context, root sysroot.Root, r profile.RAM, final *report.Final, logf func(string, ...any)) error {
	freeMB, err := ramtest.FreeMB(root)
	if err != nil {
		return fmt.Errorf("reading free RAM: %w", err)
	}
	mb := freeMB * r.FreePercent / 100
	final.RAM = &report.RAM{TestedMB: mb}
	logf("testing %d MiB of RAM (%d%% of %d MiB free)", mb, r.FreePercent, freeMB)

	if d := r.Stressapptest.Duration; d > 0 {
		o, err := ramtest.Stressapptest(ctx, mb, d)
		if err != nil {
			logf("%s", o.Output)
			return err
		}
		if o.Mismatches > 0 {
			logf("stressapptest reported %d miscompare(s)\n%s", o.Mismatches, o.Output)
			final.Errors.VerificationMismatches += o.Mismatches
			if final.FirstFailingAddress == nil {
				final.FirstFailingAddress = o.FirstFailure
			}
		}
	}
	if loops := r.MemtesterLoops; loops > 0 {
		o, err := ramtest.Memtester(ctx, mb, loops)
		if err != nil {
			logf("%s", o.Output)
			return err
		}
		if o.Mismatches > 0 {
			logf("memtester reported %d failure(s)\n%s", o.Mismatches, o.Output)
			final.Errors.VerificationMismatches += o.Mismatches
			if final.FirstFailingAddress == nil {
				final.FirstFailingAddress = o.FirstFailure
			}
		}
	}
	return nil
}
