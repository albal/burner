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
	"slices"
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
	Thermal   Thermal   `toml:"thermal"`
	// RAM is the RAM verification stage; nil if the Profile has no [ram].
	RAM *RAM `toml:"ram"`
	ECC ECC  `toml:"ecc"`
	// Laptop sets the laptop safety rules.
	Laptop Laptop `toml:"laptop"`
	// Technician marks a Profile meant for a technician at the machine (USB
	// or bench) rather than an unattended lane: such a Run also warns on
	// screen when laptop safety rules apply.
	Technician bool `toml:"technician"`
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
	// Workloads are run one after another, in order, sharing Duration
	// equally. Default: all of AllWorkloads.
	Workloads []Workload `toml:"workloads"`
}

// Workload is a class of CPU verification workload. Every workload uses only
// stressors that verify their results.
type Workload string

const (
	Integer Workload = "integer" // integer/ALU
	Cache   Workload = "cache"   // cache coherency
	FPSIMD  Workload = "fp-simd" // floating point and SIMD, SSE through AVX-512 where present
	Mixed   Workload = "mixed"   // CPU + cache + memory controller at once
)

// AllWorkloads lists every Workload in the order a Profile that does not
// choose runs them.
var AllWorkloads = []Workload{Integer, Cache, FPSIMD, Mixed}

// Thermal sets the thermal abort threshold.
type Thermal struct {
	// CriticalCelsius: a Run whose machine has any hwmon temperature sensor
	// at or above it stops with an ABORT Verdict.
	CriticalCelsius float64 `toml:"critical_celsius"`
	// PollInterval is how often temperatures and throttle flags are checked
	// while tests run.
	PollInterval Duration `toml:"poll_interval"`
}

// Laptop sets how a Run on a machine identified as a laptop treats heavy
// workloads (fp-simd: AVX and wider).
type Laptop struct {
	HeavyWorkloads LaptopRule `toml:"heavy_workloads"`
}

// LaptopRule is what heavy workloads do on a laptop.
type LaptopRule string

const (
	// RampUp runs each heavy workload at stepped part loads before full
	// load. The default.
	RampUp LaptopRule = "ramp-up"
	// FullLoad runs heavy workloads at full load at once, as on a desktop.
	FullLoad LaptopRule = "full"
	// AbortOnLaptop ends the Run as ABORT instead of running heavy
	// workloads.
	AbortOnLaptop LaptopRule = "abort"
)

// DefaultThermal is the Thermal setting of a Profile that leaves it out.
var DefaultThermal = Thermal{CriticalCelsius: 95, PollInterval: Duration{time.Second}}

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
	return Profile{EndOfRun: PowerOff, Heartbeat: DefaultHeartbeat, Thermal: DefaultThermal, Laptop: Laptop{HeavyWorkloads: RampUp}}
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
	if p.CPU.Workloads == nil {
		p.CPU.Workloads = slices.Clone(AllWorkloads)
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
	if p.Thermal.CriticalCelsius <= 0 {
		errs = append(errs, errors.New("thermal.critical_celsius must be positive"))
	}
	if p.Thermal.PollInterval.Duration <= 0 {
		errs = append(errs, errors.New("thermal.poll_interval must be positive"))
	}
	if p.CPU.Workloads != nil && len(p.CPU.Workloads) == 0 {
		errs = append(errs, errors.New("cpu.workloads must not be empty"))
	}
	for _, w := range p.CPU.Workloads {
		if !slices.Contains(AllWorkloads, w) {
			errs = append(errs, fmt.Errorf("cpu.workloads: unknown workload %q (known: %s)", w, joinWorkloads(AllWorkloads)))
		}
	}
	switch p.Laptop.HeavyWorkloads {
	case RampUp, FullLoad, AbortOnLaptop:
	default:
		errs = append(errs, fmt.Errorf("laptop.heavy_workloads %q is not one of ramp-up, full, abort", p.Laptop.HeavyWorkloads))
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

func joinWorkloads(ws []Workload) string {
	s := make([]string, len(ws))
	for i, w := range ws {
		s[i] = string(w)
	}
	return strings.Join(s, ", ")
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
