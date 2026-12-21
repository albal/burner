// Package ramtest verifies RAM from Linux (ADR-0002) with stressapptest and
// memtester, and interprets their outcome.
package ramtest

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/albal/burner/internal/report"
	"github.com/albal/burner/internal/sysroot"
)

// Outcome is what a completed RAM tool run found.
type Outcome struct {
	// Mismatches counts the miscompares the tool reported. Zero means the
	// RAM it tested passed.
	Mismatches int
	// FirstFailure is where the first miscompare was found; nil if there
	// was none or the tool did not say where.
	FirstFailure *report.FailingAddress
	Output       string
}

// FreeMB returns the machine's free RAM, MemAvailable in /proc/meminfo, in
// MiB.
func FreeMB(root sysroot.Root) (int, error) {
	data, err := root.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, err
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		rest, ok := strings.CutPrefix(sc.Text(), "MemAvailable:")
		if !ok {
			continue
		}
		kb, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "kB")))
		if err != nil {
			return 0, fmt.Errorf("/proc/meminfo: MemAvailable: %w", err)
		}
		return kb / 1024, nil
	}
	return 0, errors.New("/proc/meminfo has no MemAvailable")
}

// Stressapptest runs stressapptest over mb MiB for d.
//
// stressapptest exits 1 both when it found hardware problems and when it
// failed for another reason, so its "Status:" line decides: "discovered HW
// problems" is an Outcome with Mismatches; anything else that is not a PASS
// is an error.
func Stressapptest(ctx context.Context, mb int, d time.Duration) (Outcome, error) {
	args := []string{"-M", strconv.Itoa(mb), "-s", strconv.Itoa(int(d.Seconds())), "-W", "--no_timestamps"}
	o, _, err := run(ctx, "stressapptest", args)
	status := lastLineWithPrefix(o.Output, "Status: ")
	switch {
	case err == nil && strings.HasPrefix(status, "PASS"):
		return o, nil
	case strings.HasPrefix(status, "FAIL - test discovered HW problems"):
		o.Mismatches, o.FirstFailure = stressapptestMiscompares(o.Output)
		return o, nil
	case status != "":
		return o, fmt.Errorf("stressapptest: %s", status)
	case err != nil:
		return o, fmt.Errorf("stressapptest: %w", err)
	default:
		return o, errors.New("stressapptest: no Status line")
	}
}

var (
	// "Hardware Error: miscompare on CPU 5(<-5) at 0x7f3c1a2b4008(0x1234567008:DIMM Unknown): ..."
	// (also "Page Error:", "Block Error:" and tag miscompares "... Tag from 0x...(0x...:...)").
	saMiscompareAt = regexp.MustCompile(`(?:at|from) (0x[0-9a-fA-F]+)\((0x[0-9a-fA-F]+):`)
	// "Stats: Found 2 hardware incidents"
	saIncidents = regexp.MustCompile(`^Stats: Found (\d+) hardware incidents`)
)

// stressapptestMiscompares reads how many miscompares a failed stressapptest
// run found (at least one) and where the first was.
func stressapptestMiscompares(output string) (int, *report.FailingAddress) {
	n, lines := 0, 0
	var first *report.FailingAddress
	for line := range strings.Lines(output) {
		if m := saIncidents.FindStringSubmatch(line); m != nil {
			n, _ = strconv.Atoi(m[1])
		}
		if !strings.Contains(line, " Error: ") || !strings.Contains(line, "miscompare") {
			continue
		}
		m := saMiscompareAt.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		lines++
		if first == nil {
			first = &report.FailingAddress{Tool: "stressapptest", VirtualAddress: m[1]}
			// stressapptest prints 0x0 when it could not resolve the physical address.
			if v, err := strconv.ParseUint(m[2], 0, 64); err == nil && v != 0 {
				first.PhysicalAddress = m[2]
			}
		}
	}
	return max(n, lines, 1), first
}

// memtester exit status bits (memtester.c).
const (
	memtesterNonStarter   = 0x01 // could not start: bad arguments, allocation or mlock failure
	memtesterAddressLines = 0x02 // the Stuck Address test failed
	memtesterOtherTest    = 0x04 // another test failed
)

// Memtester runs memtester over mb MiB for the given number of loops. A run
// in which a test failed is an Outcome with Mismatches; a run that could not
// start or ended any other way is an error.
func Memtester(ctx context.Context, mb, loops int) (Outcome, error) {
	o, stderr, err := run(ctx, "memtester", []string{strconv.Itoa(mb) + "M", strconv.Itoa(loops)})
	var exit *exec.ExitError
	switch {
	case err == nil:
		return o, nil
	case !errors.As(err, &exit) || exit.ExitCode() < 0:
		return o, fmt.Errorf("memtester: %w", err)
	case exit.ExitCode()&memtesterNonStarter != 0:
		return o, fmt.Errorf("memtester could not start: %w", err)
	case exit.ExitCode()&(memtesterAddressLines|memtesterOtherTest) != 0:
		o.Mismatches, o.FirstFailure = memtesterFailures(stderr)
		return o, nil
	default:
		return o, fmt.Errorf("memtester: %w", err)
	}
}

// "FAILURE: 0x5555555555555555 != 0x5555555555555554 at offset 0x0a3f1c08."
// "FAILURE: possible bad address line at offset 0x0a3f1c08."
var mtFailureAt = regexp.MustCompile(`^FAILURE: .* at offset (0x[0-9a-fA-F]+)`)

// memtesterFailures counts the FAILURE lines memtester wrote to stderr (at
// least one) and reads where the first was. memtester gives offsets into its own
// buffer, not physical addresses.
func memtesterFailures(output string) (int, *report.FailingAddress) {
	n := 0
	var first *report.FailingAddress
	for line := range strings.Lines(output) {
		// memtester draws progress with backspaces; a FAILURE line may follow them.
		line = line[strings.LastIndexByte(line, '\b')+1:]
		if !strings.HasPrefix(line, "FAILURE: ") {
			continue
		}
		n++
		if m := mtFailureAt.FindStringSubmatch(line); m != nil && first == nil {
			first = &report.FailingAddress{Tool: "memtester", BufferOffset: m[1]}
		}
	}
	return max(n, 1), first
}

// run runs a tool, returning its combined output in the Outcome and its
// stderr on its own.
func run(ctx context.Context, tool string, args []string) (Outcome, string, error) {
	cmd := exec.CommandContext(ctx, tool, args...)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, io.MultiWriter(&out, &stderr)
	err := cmd.Run()
	return Outcome{Output: out.String()}, stderr.String(), err
}

// lastLineWithPrefix returns the rest of the last line of output that starts
// with prefix, or "".
func lastLineWithPrefix(output, prefix string) string {
	var found string
	for line := range strings.Lines(output) {
		if rest, ok := strings.CutPrefix(strings.TrimRight(line, "\r\n"), prefix); ok {
			found = rest
		}
	}
	return found
}
