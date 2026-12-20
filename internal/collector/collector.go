// Package collector is the reference Collector: a minimal implementation of
// the Collector contract that writes every Report it receives to disk.
//
// Layout on disk: <dir>/<run_id>/<seq>-<kind>.json, where seq (0001, 0002,
// ...) is the order in which the Collector received that Run's Reports. Each
// file holds the message exactly as the controller sent it.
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

	"github.com/albal/burner/internal/report"
)

// maxReportBytes bounds a single Report message.
const maxReportBytes = 4 << 20

// runIDPattern restricts Run IDs to names that are safe as a directory.
var runIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// Collector stores Reports under Dir.
type Collector struct {
	Dir string
	mu  sync.Mutex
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
	var env report.Envelope
	if err := json.Unmarshal(body, &env); err != nil {
		http.Error(w, "Report is not valid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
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
	if err := c.store(env, body); err != nil {
		http.Error(w, "storing Report: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// store writes one Report as the next file in its Run's directory.
func (c *Collector) store(env report.Envelope, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	runDir := filepath.Join(c.Dir, env.RunID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return err
	}
	existing, err := filepath.Glob(filepath.Join(runDir, "*.json"))
	if err != nil {
		return err
	}
	name := fmt.Sprintf("%04d-%s.json", len(existing)+1, env.Kind)
	tmp := filepath.Join(runDir, "."+name+".tmp")
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(runDir, name))
}
