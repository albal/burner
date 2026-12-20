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
}

// ProfileRef identifies the Profile a Run uses.
type ProfileRef struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Started is sent when a Run begins.
type Started struct {
	Envelope
	// Heartbeat tells the Collector how often to expect Heartbeats and when
	// to give up on the Run.
	Heartbeat HeartbeatSettings `json:"heartbeat"`
}

// HeartbeatSettings are a Run's Heartbeat interval and missed-Heartbeat
// timeout. A Collector gives the Run an ABORT Verdict when TimeoutSeconds pass
// without any Report from it and no final Report has arrived.
type HeartbeatSettings struct {
	IntervalSeconds float64 `json:"interval_seconds"`
	TimeoutSeconds  float64 `json:"timeout_seconds"`
}

// Heartbeat is sent periodically while a Run is alive.
type Heartbeat struct {
	Envelope
	Telemetry Telemetry `json:"telemetry"`
	Progress  Progress  `json:"progress"`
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

// FlagState is the state of a throttle flag. It is Unknown when it could not
// be read (e.g. kernel lockdown blocks MSR access); it is never guessed.
type FlagState string

const (
	FlagActive   FlagState = "active"
	FlagInactive FlagState = "inactive"
	FlagUnknown  FlagState = "unknown"
)

// Throttle holds the CPU throttle flags, each "active" if any CPU reports it.
type Throttle struct {
	Thermal    FlagState `json:"thermal"`     // thermal throttling now
	PROCHOT    FlagState `json:"prochot"`     // PROCHOT#/FORCEPR# asserted now
	PowerLimit FlagState `json:"power_limit"` // clocks limited by power now
	// UnknownReason says why the flags are unknown, if they are.
	UnknownReason string `json:"unknown_reason,omitempty"`
}

// Progress is how far a Run has got.
type Progress struct {
	Test           string  `json:"test"` // the test running now, e.g. "cpu"
	ElapsedSeconds float64 `json:"elapsed_seconds"`
	PlannedSeconds float64 `json:"planned_seconds"`
}

// Final is sent when a Run reaches its Verdict.
type Final struct {
	Envelope
	Verdict        Verdict     `json:"verdict"`
	Errors         ErrorCounts `json:"errors"`
	ElapsedSeconds float64     `json:"elapsed_seconds"`
	Warnings       []string    `json:"warnings"`
	Injected       bool        `json:"injected"`
}

// ErrorCounts are the error counters in a final Report.
type ErrorCounts struct {
	// VerificationMismatches counts results a test tool found to be wrong.
	VerificationMismatches int `json:"verification_mismatches"`
}
