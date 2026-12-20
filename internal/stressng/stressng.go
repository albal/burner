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
	"strings"
	"syscall"
	"time"
)

// stress-ng exit statuses (see stress-ng(1), EXIT STATUS).
const (
	exitSuccess        = 0
	exitStressorFailed = 2 // one or more stressors failed, incl. --verify mismatches
)

// CPU describes a CPU verification run.
type CPU struct {
	Timeout time.Duration // how long stress-ng runs its stressors
}

// Outcome is what a completed stress-ng run found.
type Outcome struct {
	// Mismatches counts verification failures stress-ng reported. Zero means
	// every stressor passed.
	Mismatches int
	Output     string
}

// RunCPU runs the CPU stressors on every online CPU with --verify. It returns
// an error when stress-ng could not run or ended without a usable answer;
// a run that detected mismatches is an Outcome, not an error.
func RunCPU(ctx context.Context, c CPU) (Outcome, error) {
	args := []string{
		"--cpu", "0", "--cpu-method", "all",
		"--verify",
		// Whole seconds, at least 1: "--timeout 0" means run forever.
		"--timeout", fmt.Sprintf("%ds", max(1, int(math.Ceil(c.Timeout.Seconds())))),
		"--metrics-brief",
	}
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
		o.Mismatches = max(countFailLines(o.Output), 1)
		return o, nil
	default:
		return o, fmt.Errorf("stress-ng: %w", err)
	}
}

// countFailLines counts stress-ng's "fail:" log lines, one per failure a
// stressor reported.
func countFailLines(output string) int {
	n := 0
	for line := range strings.Lines(output) {
		if strings.Contains(line, " fail: ") {
			n++
		}
	}
	return n
}
