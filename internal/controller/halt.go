package controller

import (
	"fmt"
	"io"
	"strings"

	"github.com/albal/burner/internal/report"
)

// Console size the halt screen fills: the classic VGA/serial text console.
const (
	screenCols = 80
	screenRows = 25
)

// verdictColours are the ANSI SGR codes (background; foreground) for each
// Verdict on the halt screen: green PASS, red FAIL, yellow ABORT.
var verdictColours = map[report.Verdict]string{
	report.PASS:  "42;97",
	report.FAIL:  "41;97",
	report.ABORT: "43;30",
}

// showHalt fills the console with the Run's Verdict and Run ID, colour-coded
// by Verdict, for an operator walking the lane after the final Report could
// not be delivered.
func showHalt(console io.Writer, v report.Verdict, runID string, dest destination) {
	colour, ok := verdictColours[v]
	if !ok {
		colour = verdictColours[report.ABORT]
	}
	body := []string{
		"",
		"BURNER",
		"",
		"VERDICT: " + string(v),
		"",
		"Run ID: " + runID,
		"",
		"The final Report could not be delivered to",
		dest.String(),
	}
	if _, toCollector := dest.(*sender); toCollector {
		body = append(body, "The Collector will time this Run out as ABORT.")
	}
	body = append(body,
		"Record this Verdict and Run ID by hand.",
	)
	top := (screenRows - len(body)) / 2
	var b strings.Builder
	fmt.Fprintf(&b, "\x1b[%sm\x1b[2J\x1b[H", colour) // set colours, clear screen, home
	for row := 0; row < screenRows; row++ {
		line := ""
		if i := row - top; i >= 0 && i < len(body) {
			line = body[i]
		}
		pad := max(0, (screenCols-len(line))/2)
		line = strings.Repeat(" ", pad) + line
		line += strings.Repeat(" ", max(0, screenCols-len(line)))
		b.WriteString(line)
		if row < screenRows-1 {
			b.WriteString("\r\n")
		}
	}
	b.WriteString("\x1b[0m\r\n")
	io.WriteString(console, b.String())
}
