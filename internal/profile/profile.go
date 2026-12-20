// Package profile loads Profiles: named, versioned TOML definitions of what a
// Run does. Built-in Profiles are embedded in the controller binary; a PXE
// server may serve its own over HTTP. See docs/profiles.md for the format and
// the selection rule.
package profile

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Default is the Profile a Run uses when the kernel command line has no
// profile=.
const Default = "standard"

// EndOfRun is what the machine does after its final Report is delivered.
type EndOfRun string

const (
	PowerOff EndOfRun = "poweroff"
	Reboot   EndOfRun = "reboot"
	Halt     EndOfRun = "halt"
)

// Profile is a parsed, validated Profile. Later settings (workloads, safety)
// are added as further tables.
type Profile struct {
	Name      string    `toml:"name"`
	Version   string    `toml:"version"`
	EndOfRun  EndOfRun  `toml:"end_of_run"`
	Heartbeat Heartbeat `toml:"heartbeat"`
	CPU       CPU       `toml:"cpu"`
	// RAM is the RAM verification stage; nil if the Profile has no [ram].
	RAM *RAM `toml:"ram"`
	ECC ECC  `toml:"ecc"`
	// Inject makes the Run an Injected Run: the controller treats one
	// verification result as a mismatch. Test-only.
	Inject bool `toml:"inject"`
}

// ECC sets the Verdict rule for ECC memory errors counted during a Run. Any
// uncorrected error is a FAIL whatever the threshold.
type ECC struct {
	// CorrectedThreshold is how many corrected errors a Run tolerates; more
	// is a FAIL. Default 0.
	CorrectedThreshold int `toml:"corrected_threshold"`
}

// Heartbeat sets how often a Run sends Heartbeats and how many a Collector may
// miss before it gives the Run an ABORT Verdict.
type Heartbeat struct {
	Interval Duration `toml:"interval"`
	Missed   int      `toml:"missed"`
}

// Timeout is how long a Collector waits without a Report from a Run before
// giving it an ABORT Verdict: Missed Heartbeat intervals.
func (h Heartbeat) Timeout() time.Duration {
	return time.Duration(h.Missed) * h.Interval.Duration
}

// CPU sets the CPU verification stage.
type CPU struct {
	Duration Duration `toml:"duration"`
}

// RAM sets the RAM verification stage: which tools test how much of the
// machine's free RAM, and for how long. At least one tool must be set.
type RAM struct {
	// FreePercent is the share of free RAM (MemAvailable) each tool tests.
	FreePercent int `toml:"free_percent"`
	// Stressapptest is how long stressapptest runs; zero skips it.
	Stressapptest Duration `toml:"stressapptest"`
	// MemtesterLoops is how many loops memtester runs; zero skips it.
	MemtesterLoops int `toml:"memtester_loops"`
}

// DefaultFreePercent is the share of free RAM tested when [ram] leaves out
// free_percent. The rest is left to the kernel and the controller.
const DefaultFreePercent = 90

// MaxFreePercent bounds free_percent: testing all free RAM would leave
// nothing for the kernel and the controller.
const MaxFreePercent = 95

// Duration is a time.Duration written in TOML as a Go duration string ("30s",
// "10m", "8h").
type Duration struct{ time.Duration }

func (d *Duration) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(string(b))
	if err != nil {
		return err
	}
	d.Duration = v
	return nil
}

// DefaultHeartbeat is the Heartbeat setting of a Profile that leaves it out.
var DefaultHeartbeat = Heartbeat{Interval: Duration{30 * time.Second}, Missed: 3}

// defaults are the values a Profile gets for settings it leaves out.
func defaults() Profile {
	return Profile{EndOfRun: PowerOff, Heartbeat: DefaultHeartbeat}
}

// Parse decodes and validates a Profile. Unknown keys are an error, so a
// misspelt setting is never silently ignored.
func Parse(data []byte) (Profile, error) {
	p := defaults()
	md, err := toml.NewDecoder(bytes.NewReader(data)).Decode(&p)
	if err != nil {
		return Profile{}, fmt.Errorf("invalid Profile: %w", err)
	}
	if extra := md.Undecoded(); len(extra) > 0 {
		keys := make([]string, len(extra))
		for i, k := range extra {
			keys[i] = k.String()
		}
		return Profile{}, fmt.Errorf("invalid Profile: unknown setting(s) %s", strings.Join(keys, ", "))
	}
	if p.RAM != nil && !md.IsDefined("ram", "free_percent") {
		p.RAM.FreePercent = DefaultFreePercent
	}
	if err := p.validate(); err != nil {
		return Profile{}, fmt.Errorf("invalid Profile %q: %w", p.Name, err)
	}
	return p, nil
}

func (p Profile) validate() error {
	var errs []error
	if p.Name == "" {
		errs = append(errs, errors.New("name is required"))
	}
	if p.Version == "" {
		errs = append(errs, errors.New("version is required"))
	}
	switch p.EndOfRun {
	case PowerOff, Reboot, Halt:
	default:
		errs = append(errs, fmt.Errorf("end_of_run %q is not one of poweroff, reboot, halt", p.EndOfRun))
	}
	if p.Heartbeat.Interval.Duration <= 0 {
		errs = append(errs, errors.New("heartbeat.interval must be positive"))
	}
	if p.Heartbeat.Missed < 1 {
		errs = append(errs, errors.New("heartbeat.missed must be at least 1"))
	}
	if p.CPU.Duration.Duration < time.Second {
		errs = append(errs, errors.New("cpu.duration must be at least 1s"))
	}
	if p.ECC.CorrectedThreshold < 0 {
		errs = append(errs, errors.New("ecc.corrected_threshold must not be negative"))
	}
	if r := p.RAM; r != nil {
		if r.FreePercent < 1 || r.FreePercent > MaxFreePercent {
			errs = append(errs, fmt.Errorf("ram.free_percent must be from 1 to %d", MaxFreePercent))
		}
		if r.Stressapptest.Duration != 0 && r.Stressapptest.Duration < time.Second {
			errs = append(errs, errors.New("ram.stressapptest must be at least 1s"))
		}
		if r.MemtesterLoops < 0 {
			errs = append(errs, errors.New("ram.memtester_loops must not be negative"))
		}
		if r.Stressapptest.Duration == 0 && r.MemtesterLoops == 0 {
			errs = append(errs, errors.New("[ram] must set stressapptest, memtester_loops or both"))
		}
	}
	return errors.Join(errs...)
}

//go:embed builtin/*.toml
var builtinFS embed.FS

// BuiltIn returns the built-in Profile with the given name.
func BuiltIn(name string) (Profile, error) {
	data, err := builtinFS.ReadFile("builtin/" + name + ".toml")
	if err != nil {
		return Profile{}, fmt.Errorf("unknown Profile %q (built-in Profiles: %s)", name, strings.Join(BuiltInNames(), ", "))
	}
	return Parse(data)
}

// BuiltInNames lists the built-in Profiles.
func BuiltInNames() []string {
	files, _ := fs.Glob(builtinFS, "builtin/*.toml")
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = strings.TrimSuffix(strings.TrimPrefix(f, "builtin/"), ".toml")
	}
	sort.Strings(names)
	return names
}
