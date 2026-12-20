package controller

import (
	"context"
	"fmt"
	"time"

	"github.com/albal/burner/internal/profile"
	"github.com/albal/burner/internal/ramtest"
	"github.com/albal/burner/internal/report"
	"github.com/albal/burner/internal/sysroot"
)

// memtesterMaxPerGiB is the longest one memtester loop may take per GiB
// tested before it counts as hung. A loop typically takes a few minutes per
// GiB.
const memtesterMaxPerGiB = 30 * time.Minute

// verifyRAM runs RAM verification (ADR-0002) over the Profile's
// share of free RAM and adds what it found to final. It returns an error when
// RAM verification could not complete.
func verifyRAM(tests *testRunner, root sysroot.Root, r profile.RAM, final *report.Final) error {
	logf := tests.logf
	freeMB, err := ramtest.FreeMB(root)
	if err != nil {
		return fmt.Errorf("reading free RAM: %w", err)
	}
	mb := freeMB * r.FreePercent / 100
	final.RAM = &report.RAM{TestedMB: mb}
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
		if o.Mismatches > 0 {
			logf("stressapptest reported %d miscompare(s)\n%s", o.Mismatches, o.Output)
			final.Errors.VerificationMismatches += o.Mismatches
			if final.FirstFailingAddress == nil {
				final.FirstFailingAddress = o.FirstFailure
			}
		}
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
