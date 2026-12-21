// Package stressng runs stress-ng with result verification and interprets its
// outcome.
package stressng

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// stress-ng exit statuses (see stress-ng(1), EXIT STATUS).
const (
	exitSuccess        = 0
	exitStressorFailed = 2 // one or more stressors failed: --verify mismatches, or a stressor that could not run
)

// Stressors are the stress-ng options that select a workload's stressors.
// Every stressor here verifies its results with --verify (VERIFY_OPTIONAL) or
// always (VERIFY_ALWAYS); load-only stressors such as cache, memthrash and
// mcontend, which cannot detect corruption, are deliberately left out. The
// stressors run at the same time.
type Stressors []string

// Workload stressors, by Profile workload name. They need stress-ng 0.17 or
// later (Debian trixie ships 0.19).
var (
	// Integer/ALU: every cpu method, integer arithmetic and bit operations.
	Integer = Stressors{"--cpu", "0", "--cpu-method", "all", "--intmath", "0", "--bitops", "0"}
	// Cache coherency: cache lines shared between CPUs, and the L1 cache.
	Cache = Stressors{"--cacheline", "0", "--l1cache", "0"}
	// FP/SIMD: stress-ng builds these with compiler target clones, so they
	// run SSE, AVX, AVX2 or AVX-512 code paths, whichever the CPU has.
	FPSIMD = Stressors{"--fp", "0", "--fma", "0", "--vecmath", "0", "--vecwide", "0", "--vecfp", "0", "--matrix", "0"}
	// Mixed: CPU, cache, and memory-controller load at once. vm is limited to
	// two instances and a quarter of available memory between them, leaving
	// room for the rest of the machine.
	Mixed = Stressors{"--cpu", "0", "--cpu-method", "all", "--cacheline", "0", "--stream", "0",
		"--vm", "2", "--vm-bytes", "25%", "--vm-method", "all"}
)

// WithInstances returns the stressors with every "one per online CPU"
// instance count (0) replaced by n, for a run at part load. Stressors with a
// fixed count (e.g. "--vm 2") keep it.
func (s Stressors) WithInstances(n int) Stressors {
	out := slices.Clone(s)
	for i := 1; i < len(out); i++ {
		if out[i] == "0" && strings.HasPrefix(out[i-1], "--") {
			out[i] = strconv.Itoa(n)
		}
	}
	return out
}

// CPU describes a CPU verification run.
type CPU struct {
	Stressors Stressors     // what to run
	Timeout   time.Duration // how long stress-ng runs its stressors
}

// Outcome is what a completed stress-ng run found.
type Outcome struct {
	// Mismatches counts verification failures stress-ng reported. Zero means
	// every stressor passed.
	Mismatches int
	Output     string
}

// RunCPU runs the stressors, with --verify, for the timeout. It returns
// an error when stress-ng could not run or ended without a usable answer,
// including exit status 2 with no verification failure reported (a stressor
// that failed to run); a run that detected mismatches is an Outcome, not an
// error.
func RunCPU(ctx context.Context, c CPU) (Outcome, error) {
	args := append(slices.Clone(c.Stressors),
		"--verify",
		// Whole seconds, at least 1: "--timeout 0" means run forever.
		"--timeout", fmt.Sprintf("%ds", max(1, int(math.Ceil(c.Timeout.Seconds())))),
		"--metrics-brief",
	)
	cmd := exec.CommandContext(ctx, "stress-ng", args...)
	// stress-ng forks its stressors: on cancellation kill the whole group,
	// and stop waiting for output if a process will not die.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	o := Outcome{Output: out.String()}

	var exit *exec.ExitError
	switch {
	case err == nil:
		return o, nil
	case errors.As(err, &exit) && exit.ExitCode() == exitStressorFailed:
		// Exit 2 covers verification failures and stressors that failed to
		// run; only the former report "fail:" lines.
		if o.Mismatches = countFailLines(o.Output); o.Mismatches == 0 {
			return o, fmt.Errorf("stress-ng: a stressor failed without reporting a verification failure (%w)", err)
		}
		return o, nil
	default:
		return o, fmt.Errorf("stress-ng: %w", err)
	}
}

// failLine matches a stress-ng "fail:" log line (pr_fail), the type of line a
// stressor reports a verification failure with, optionally timestamped:
// "stress-ng: fail:  [4215] cpu: ..." or "stress-ng: 12:34:56.78 fail:  [4215] ...".
var failLine = regexp.MustCompile(`^stress-ng: (?:\S+ )?fail: +\[`)

// countFailLines counts stress-ng's "fail:" log lines, one per verification
// failure a stressor reported.
func countFailLines(output string) int {
	n := 0
	for line := range strings.Lines(output) {
		if failLine.MatchString(line) {
			n++
		}
	}
	return n
}
