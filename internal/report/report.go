// Package report defines the Report contract between the controller and a
// Collector: versioned JSON messages POSTed to {report_url}/v1/reports.
//
// Every message carries the Envelope fields (schema_version, kind, run_id,
// ...); each kind adds its own fields at the top level of the same JSON
// object. A Collector routes on kind and stores messages keyed by run_id.
package report

import "time"

// SchemaVersion is the version of the Report JSON schema this build speaks.
// Bump it on any incompatible change.
const SchemaVersion = 1

// Path is where a Collector accepts Report messages, relative to report_url.
const Path = "/v1/reports"

// Kind names a Report message.
type Kind string

const (
	KindStarted   Kind = "started"
	KindHeartbeat Kind = "heartbeat"
	KindFinal     Kind = "final"
)

// Verdict is the outcome of a Run.
type Verdict string

const (
	PASS  Verdict = "PASS"
	FAIL  Verdict = "FAIL"
	ABORT Verdict = "ABORT"
)

// Envelope is the part of every Report message.
type Envelope struct {
	SchemaVersion int        `json:"schema_version"`
	Kind          Kind       `json:"kind"`
	RunID         string     `json:"run_id"`
	SentAt        time.Time  `json:"sent_at"`
	Profile       ProfileRef `json:"profile"`
	Machine       MachineID  `json:"machine"`
	// Injected is true in every Report of an Injected Run, whose Profile
	// deliberately corrupted a verification result, and false in all others.
	Injected bool `json:"injected"`
}

// Header returns the message's Envelope; every Report message has it by
// embedding Envelope, so every message is a Message.
func (e Envelope) Header() Envelope { return e }

// Message is any Report message: Started, Heartbeat or Final.
type Message interface {
	Header() Envelope
}

// MachineID ties a Run to a physical machine: the SMBIOS system UUID and
// serial. A field the firmware does not provide is absent, never guessed.
type MachineID struct {
	SystemUUID string `json:"system_uuid,omitempty"`
	Serial     string `json:"serial,omitempty"`
}

// ProfileRef identifies the Profile a Run uses.
type ProfileRef struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// String is the Profile's name and version for people, e.g. "standard v3",
// or "lane7 (no version)" when the Run could not load the Profile.
func (p ProfileRef) String() string {
	if p.Version == "" {
		return p.Name + " (no version)"
	}
	return p.Name + " v" + p.Version
}

// Started is sent when a Run begins.
type Started struct {
	Envelope
	// Heartbeat tells the Collector when to give up on the Run.
	Heartbeat HeartbeatSettings `json:"heartbeat"`
	Inventory Inventory         `json:"inventory"`
}

// HeartbeatSettings are a Run's Heartbeat interval and how many Heartbeats
// the Collector may miss before it gives the Run an ABORT Verdict.
type HeartbeatSettings struct {
	IntervalSeconds float64 `json:"interval_seconds"`
	Missed          int     `json:"missed"`
}

// Inventory is the machine's hardware inventory. Every field is optional:
// what the machine does not expose, or exposes only as a firmware
// placeholder, is absent rather than guessed.
type Inventory struct {
	Board *Board `json:"board,omitempty"`
	BIOS  *BIOS  `json:"bios,omitempty"`
	CPUs  []CPU  `json:"cpus,omitempty"`  // SMBIOS type 4, one per socket
	DIMMs []DIMM `json:"dimms,omitempty"` // SMBIOS type 17, one per slot
	SPD   []SPD  `json:"spd,omitempty"`   // one per SPD EEPROM found on the SMBus
}

// SPD is one memory module's Serial Presence Detect EEPROM. Its serial
// number matches the module's SMBIOS DIMM serial on most firmware.
type SPD struct {
	Device     string `json:"device"` // I2C device, e.g. "0-0050"
	MemoryType string `json:"memory_type,omitempty"`
	Serial     string `json:"serial,omitempty"`
	PartNumber string `json:"part_number,omitempty"`
	// ChecksumOK is false if the EEPROM's CRC does not match its contents:
	// a corrupt SPD. It is a flag in the Report and does not on its own
	// change the Verdict. Absent if the checksum could not be checked.
	ChecksumOK *bool `json:"checksum_ok,omitempty"`
}

// Board is the baseboard (SMBIOS type 2).
type Board struct {
	Vendor string `json:"vendor,omitempty"`
	Name   string `json:"name,omitempty"`
	Serial string `json:"serial,omitempty"`
}

// BIOS is the system firmware (SMBIOS type 0).
type BIOS struct {
	Vendor  string `json:"vendor,omitempty"`
	Version string `json:"version,omitempty"`
	Date    string `json:"date,omitempty"`
}

// CPU is one processor socket (SMBIOS type 4).
type CPU struct {
	Socket       string `json:"socket,omitempty"`
	Manufacturer string `json:"manufacturer,omitempty"`
	Version      string `json:"version,omitempty"`
	// ID is the SMBIOS Processor ID (CPUID signature and feature flags) as
	// dmidecode prints it, e.g. "57 06 05 00 FF FB EB BF".
	ID string `json:"id,omitempty"`
}

// DIMM is one memory slot (SMBIOS type 17).
type DIMM struct {
	Locator      string `json:"locator,omitempty"`
	BankLocator  string `json:"bank_locator,omitempty"`
	Populated    *bool  `json:"populated,omitempty"` // absent if the firmware does not say
	SizeMB       int    `json:"size_mb,omitempty"`
	Manufacturer string `json:"manufacturer,omitempty"`
	Serial       string `json:"serial,omitempty"`
	PartNumber   string `json:"part_number,omitempty"`
}

// Heartbeat is sent every Heartbeat interval while a Run is alive.
type Heartbeat struct {
	Envelope
	// Heartbeat repeats the started Report's settings, so a Collector that
	// never received started can still time the Run out.
	Heartbeat HeartbeatSettings `json:"heartbeat"`
	Telemetry Telemetry         `json:"telemetry"`
	Progress  Progress          `json:"progress"`
}

// Telemetry is a snapshot of the machine's thermal and clock state.
type Telemetry struct {
	Temperatures []Temperature `json:"temperatures"`
	Frequencies  []Frequency   `json:"frequencies"`
	Throttle     Throttle      `json:"throttle"`
}

// Temperature is one hwmon temperature sensor reading.
type Temperature struct {
	Chip    string  `json:"chip"`            // hwmon chip name, e.g. "coretemp"
	Sensor  string  `json:"sensor"`          // e.g. "temp1"
	Label   string  `json:"label,omitempty"` // e.g. "Package id 0"
	Celsius float64 `json:"celsius"`
}

// Frequency is one CPU's current clock frequency.
type Frequency struct {
	CPU int     `json:"cpu"`
	MHz float64 `json:"mhz"`
}

// FlagState is the state of a throttle flag. It is unknown when it could not
// be read (e.g. kernel lockdown blocks MSR access); it is never guessed.
type FlagState string

const (
	FlagActive   FlagState = "active"
	FlagInactive FlagState = "inactive"
	FlagUnknown  FlagState = "unknown"
)

// Throttle holds the CPU throttle flags, each active if any CPU reports it.
type Throttle struct {
	Thermal    FlagState `json:"thermal"`     // thermal throttling now
	PROCHOT    FlagState `json:"prochot"`     // PROCHOT#/FORCEPR# asserted now
	PowerLimit FlagState `json:"power_limit"` // clocks limited by power now
	// UnknownReason says why the flags are unknown, if they are.
	UnknownReason string `json:"unknown_reason,omitempty"`
}

// TestName names a test a Run runs, in Progress.
type TestName string

const (
	CPUVerification TestName = "cpu"
	RAMVerification TestName = "ram"
)

// Progress is how far a Run has got.
type Progress struct {
	Test           TestName `json:"test"` // the test running now
	ElapsedSeconds float64  `json:"elapsed_seconds"`
	PlannedSeconds float64  `json:"planned_seconds"` // 0 if the test's duration is not known in advance
}

// Final is sent when a Run reaches its Verdict.
type Final struct {
	Envelope
	Verdict Verdict `json:"verdict"`
	// AbortReason says why the Run could not reach a PASS or FAIL Verdict;
	// set only when Verdict is ABORT.
	AbortReason    string      `json:"abort_reason,omitempty"`
	Errors         ErrorCounts `json:"errors"`
	ElapsedSeconds float64     `json:"elapsed_seconds"`
	Warnings       []string    `json:"warnings"`
	// RAM describes RAM verification; absent if the Profile has
	// none.
	RAM *RAM `json:"ram,omitempty"`
	// FirstFailingAddress is where RAM verification first found a fault;
	// absent if it found none or the tool did not say where.
	FirstFailingAddress *FailingAddress `json:"first_failing_address,omitempty"`
	// ECC is the machine's ECC memory error counts; absent if the Run did
	// not get as far as reading them.
	ECC *ECC `json:"ecc,omitempty"`
	// LaptopSafety records the laptop safety rules the Run applied; absent
	// if the machine was not identified as a laptop.
	LaptopSafety *LaptopSafety `json:"laptop_safety,omitempty"`
}

// LaptopSafety records how a Run on a laptop treated heavy (AVX) workloads.
type LaptopSafety struct {
	// DetectedBy says what identified the machine as a laptop, e.g.
	// "chassis type 10", "battery BAT0".
	DetectedBy []string `json:"detected_by"`
	// HeavyWorkloads is the Profile's laptop rule: "ramp-up" (stepped
	// ramp-up), "full" (no ramp-up) or "abort".
	HeavyWorkloads string `json:"heavy_workloads"`
	// RampUpInstances are the stressor instance counts of the ramp-up
	// steps run before full load; absent without a ramp-up.
	RampUpInstances []int `json:"ramp_up_instances,omitempty"`
}

// ECC is a Run's ECC memory error counts from EDAC. If the machine does not
// expose them (non-ECC RAM, ECC disabled, no EDAC driver) Exposed is false and
// there are no counts: unknown, not zero.
type ECC struct {
	Exposed bool `json:"exposed"`
	*ECCCounts
}

// ECCCounts are the ECC error counts of a machine that exposes them.
type ECCCounts struct {
	// Corrected and Uncorrected count the errors during the Run: between
	// the start and the end of its tests.
	Corrected   int `json:"corrected"`
	Uncorrected int `json:"uncorrected"`
	// CorrectedBeforeRun and UncorrectedBeforeRun count the errors since
	// boot, before the Run's tests started.
	CorrectedBeforeRun   int `json:"corrected_before_run"`
	UncorrectedBeforeRun int `json:"uncorrected_before_run"`
	// CorrectedThreshold is the Profile's threshold: more corrected errors
	// during the Run is a FAIL.
	CorrectedThreshold int `json:"corrected_threshold"`
}

// FailingAddress is where a RAM tool found a fault, in whichever forms the
// tool gave it. A form the tool did not give is absent.
type FailingAddress struct {
	Tool string `json:"tool"` // "stressapptest" or "memtester"
	// PhysicalAddress is the physical memory address, the one that maps to a
	// DIMM.
	PhysicalAddress string `json:"physical_address,omitempty"`
	// VirtualAddress is the address in the tool's own address space.
	VirtualAddress string `json:"virtual_address,omitempty"`
	// BufferOffset is the offset into the tool's test buffer (memtester):
	// neither a physical nor a virtual address.
	BufferOffset string `json:"buffer_offset,omitempty"`
}

// RAM is what RAM verification tested.
type RAM struct {
	// TestedMB is how much RAM, in MiB, each RAM tool tested: the Profile's
	// share of the machine's free RAM.
	TestedMB int `json:"tested_mb"`
}

// ErrorCounts are the error counters in a final Report.
type ErrorCounts struct {
	// VerificationMismatches counts results a test tool found to be wrong.
	VerificationMismatches int `json:"verification_mismatches"`
}
