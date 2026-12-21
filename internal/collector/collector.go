// Package collector is the reference Collector: a minimal implementation of
// the Collector contract that writes every Report it receives to disk.
//
// Layout on disk: <dir>/<run_id>/<seq>-<kind>.json, where seq (0001, 0002,
// ...) is the order in which the Collector received that Run's Reports. Each
// file holds the message exactly as the controller sent it.
//
// The Collector also gives a Run an ABORT Verdict when it misses Heartbeats:
// if the Run's missed-Heartbeat timeout (heartbeat.missed times
// heartbeat.interval_seconds, carried by its started Report and by every
// Heartbeat) passes with no Report from it and no final Report has arrived,
// the Collector writes a timeout record, <seq>-timeout.json, with verdict
// ABORT. The watch starts with the first Report of any kind, so a Run whose
// started Report was lost is still timed out. Reports that arrive
// later are still stored, but the Run's Verdict stays ABORT. Watches are held
// in memory: a Collector restart forgets Runs in flight.
package collector

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/albal/burner/internal/report"
)

// maxReportBytes bounds a single Report message.
const maxReportBytes = 4 << 20

// defaultTimeout applies to a Run whose Reports so far give no usable
// Heartbeat settings: 3 missed Heartbeats at the default 30 s interval.
const defaultTimeout = 90 * time.Second

// runIDPattern restricts Run IDs to names that are safe as a directory.
var runIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// KindTimeout names the record the Collector writes when it gives a Run an
// ABORT Verdict for missing Heartbeats. Controllers never send it.
const KindTimeout report.Kind = "timeout"

// Timeout is the Collector's record of a Run that missed its Heartbeats.
type Timeout struct {
	report.Envelope
	Verdict        report.Verdict `json:"verdict"`
	Reason         string         `json:"reason"`
	LastReportAt   time.Time      `json:"last_report_at"`
	TimeoutSeconds float64        `json:"timeout_seconds"`
}

// Collector stores Reports under Dir.
type Collector struct {
	Dir string

	mu   sync.Mutex
	runs map[string]*watch
}

// watch tracks one Run's Heartbeats.
type watch struct {
	timeout  time.Duration
	profile  report.ProfileRef
	machine  report.MachineID
	last     time.Time
	timer    *time.Timer
	finished bool // final Report received or timed out
}

// Handler returns the Collector's HTTP API.
func (c *Collector) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+report.Path, c.postReport)
	return mux
}

func (c *Collector) postReport(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxReportBytes))
	if err != nil {
		http.Error(w, "reading Report: "+err.Error(), http.StatusBadRequest)
		return
	}
	var msg struct {
		report.Envelope
		Heartbeat *report.HeartbeatSettings `json:"heartbeat"`
	}
	if err := json.Unmarshal(body, &msg); err != nil {
		http.Error(w, "Report is not valid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	env := msg.Envelope
	switch {
	case env.SchemaVersion != report.SchemaVersion:
		http.Error(w, fmt.Sprintf("unsupported schema_version %d (this Collector speaks %d)", env.SchemaVersion, report.SchemaVersion), http.StatusBadRequest)
		return
	case !runIDPattern.MatchString(env.RunID):
		http.Error(w, "missing or invalid run_id", http.StatusBadRequest)
		return
	case env.Kind != report.KindStarted && env.Kind != report.KindHeartbeat && env.Kind != report.KindFinal:
		http.Error(w, fmt.Sprintf("unknown Report kind %q", env.Kind), http.StatusBadRequest)
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.store(env.RunID, env.Kind, body); err != nil {
		http.Error(w, "storing Report: "+err.Error(), http.StatusInternalServerError)
		return
	}
	timeout := time.Duration(0)
	if hb := msg.Heartbeat; hb != nil && hb.IntervalSeconds > 0 && hb.Missed > 0 {
		timeout = time.Duration(float64(hb.Missed) * hb.IntervalSeconds * float64(time.Second))
	}
	c.observe(env, timeout)
	w.WriteHeader(http.StatusNoContent)
}

// observe updates a Run's watch for a Report just received, starting it on
// the Run's first Report. timeout is the Run's missed-Heartbeat timeout from
// the Report's Heartbeat settings, or 0 if it carries none. c.mu must be
// held.
func (c *Collector) observe(env report.Envelope, timeout time.Duration) {
	if c.runs == nil {
		c.runs = map[string]*watch{}
	}
	wt := c.runs[env.RunID]
	if wt == nil {
		wt = &watch{timeout: defaultTimeout}
		c.runs[env.RunID] = wt
	}
	if wt.finished {
		return
	}
	if timeout != 0 {
		wt.timeout = timeout
	}
	wt.profile, wt.machine = env.Profile, env.Machine
	wt.last = time.Now()
	if wt.timer != nil {
		wt.timer.Stop()
	}
	if env.Kind == report.KindFinal {
		wt.finished = true
		return
	}
	runID := env.RunID
	wt.timer = time.AfterFunc(wt.timeout, func() { c.expire(runID, wt) })
}

// expire gives a Run that missed its Heartbeats an ABORT Verdict.
func (c *Collector) expire(runID string, wt *watch) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if wt.finished || time.Since(wt.last) < wt.timeout {
		return // a Report arrived as the timer fired
	}
	wt.finished = true
	rec := Timeout{
		Envelope: report.Envelope{
			SchemaVersion: report.SchemaVersion,
			Kind:          KindTimeout,
			RunID:         runID,
			SentAt:        time.Now().UTC(),
			Profile:       wt.profile,
			Machine:       wt.machine,
		},
		Verdict:        report.ABORT,
		Reason:         fmt.Sprintf("no Report for %v (missed-Heartbeat timeout) and no final Report", wt.timeout),
		LastReportAt:   wt.last.UTC(),
		TimeoutSeconds: wt.timeout.Seconds(),
	}
	body, _ := json.Marshal(rec)
	if err := c.store(runID, KindTimeout, body); err != nil {
		fmt.Fprintf(os.Stderr, "burner-collector: recording ABORT for Run %s: %v\n", runID, err)
	}
}

// store writes one Report as the next file in its Run's directory. c.mu must
// be held.
func (c *Collector) store(runID string, kind report.Kind, body []byte) error {
	runDir := filepath.Join(c.Dir, runID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return err
	}
	existing, err := filepath.Glob(filepath.Join(runDir, "*.json"))
	if err != nil {
		return err
	}
	name := fmt.Sprintf("%04d-%s.json", len(existing)+1, kind)
	tmp := filepath.Join(runDir, "."+name+".tmp")
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(runDir, name))
}
