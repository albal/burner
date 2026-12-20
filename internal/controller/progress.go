package controller

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/albal/burner/internal/report"
)

// progressScreen is Stage B's read-only progress screen. It appends a short
// block of plain text to the console on each update, no wider than
// screenCols and with no escape sequences, so it reads the same on a VGA
// console and on a serial console (console=ttyS0).
type progressScreen struct {
	mu      sync.Mutex
	w       io.Writer
	runID   string
	profile report.ProfileRef
	start   time.Time
}

func newProgressScreen(w io.Writer, runID string, profile report.ProfileRef, start time.Time) *progressScreen {
	s := &progressScreen{w: w, runID: runID, profile: profile, start: start}
	s.write([]string{
		"Burner Stage B",
		"Run ID:   " + runID,
		"Profile:  " + profileLabel(profile),
	})
	return s
}

// show writes the Run's progress and the temperatures now.
func (s *progressScreen) show(p report.Progress, t report.Telemetry) {
	temps := make([]string, 0, len(t.Temperatures))
	for _, tc := range t.Temperatures {
		name := tc.Chip + " " + tc.Sensor
		if tc.Label != "" {
			name = tc.Chip + " " + tc.Label
		}
		temps = append(temps, fmt.Sprintf("%s %.1f C", name, tc.Celsius))
	}
	if len(temps) == 0 {
		temps = []string{"none readable"}
	}
	test := fmt.Sprintf("Test:     %s (%s of %s)", p.Test, formatElapsed(p.ElapsedSeconds), formatElapsed(p.PlannedSeconds))
	if p.PlannedSeconds == 0 { // duration not known in advance
		test = fmt.Sprintf("Test:     %s (%s)", p.Test, formatElapsed(p.ElapsedSeconds))
	}
	lines := []string{
		"Profile:  " + profileLabel(s.profile),
		test,
		"Elapsed:  " + formatElapsed(time.Since(s.start).Seconds()),
	}
	lines = append(lines, wrap("Temps:    ", temps, screenCols)...)
	s.write(lines)
}

// warning writes a warning: its first line prefixed "WARNING:", each
// sentence wrapped to the screen width.
func (s *progressScreen) warning(sentences ...string) {
	var lines []string
	for i, sentence := range sentences {
		prefix := "          "
		if i == 0 {
			prefix = "WARNING:  "
		}
		lines = append(lines, wrapWords(prefix, sentence, screenCols)...)
	}
	s.write(lines)
}

// wrapWords wraps text after prefix, continuing on indented lines so none is
// wider than width.
func wrapWords(prefix, text string, width int) []string {
	indent := strings.Repeat(" ", len(prefix))
	var lines []string
	line := prefix
	for _, word := range strings.Fields(text) {
		if line != prefix && line != indent && len(line)+1+len(word) > width {
			lines = append(lines, line)
			line = indent
		}
		if line != prefix && line != indent {
			line += " "
		}
		line += word
	}
	return append(lines, line)
}

// verdict writes the Run's Verdict.
func (s *progressScreen) verdict(v report.Verdict, abortReason string) {
	lines := []string{
		"Verdict:  " + string(v),
		"Elapsed:  " + formatElapsed(time.Since(s.start).Seconds()),
	}
	if abortReason != "" {
		lines = append(lines, wrap("Reason:   ", strings.Fields(abortReason), screenCols)...)
	}
	s.write(lines)
}

func (s *progressScreen) write(lines []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b strings.Builder
	b.WriteString(strings.Repeat("-", screenCols) + "\n")
	for _, l := range lines {
		if len(l) > screenCols {
			l = l[:screenCols]
		}
		b.WriteString(l + "\n")
	}
	io.WriteString(s.w, b.String())
}

func profileLabel(p report.ProfileRef) string {
	if p.Version == "" {
		return p.Name
	}
	return p.Name + " v" + p.Version
}

// wrap joins items with ", " after prefix, continuing on indented lines so
// none is wider than width.
func wrap(prefix string, items []string, width int) []string {
	indent := strings.Repeat(" ", len(prefix))
	var lines []string
	line := prefix
	for i, item := range items {
		sep := ""
		if i < len(items)-1 {
			sep = ","
		}
		if line != prefix && line != indent && len(line)+1+len(item)+len(sep) > width {
			lines = append(lines, strings.TrimRight(line, " "))
			line = indent
		}
		if line != prefix && line != indent {
			line += " "
		}
		line += item + sep
	}
	return append(lines, line)
}

// formatElapsed formats seconds as H:MM:SS.
func formatElapsed(seconds float64) string {
	d := time.Duration(seconds * float64(time.Second)).Round(time.Second)
	return fmt.Sprintf("%d:%02d:%02d", int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60)
}
