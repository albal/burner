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
	KindStarted Kind = "started"
	KindFinal   Kind = "final"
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
