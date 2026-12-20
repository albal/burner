// Package testpoint is test point 1 from the spec: the real controller binary
// run as a process against a fake machine, with stand-in tools on PATH,
// delivering Reports to the real reference Collector.
//
// Tests built on this package observe Burner only from the outside: the Reports
// the Collector received and the controller's exit behaviour.
package testpoint

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Paths of the binaries built once by Main.
var (
	controllerBin string
	collectorBin  string
)

// Main builds the controller and reference Collector, then runs the tests.
// Call it from TestMain in any package that uses this harness.
func Main(m *testing.M) {
	dir, err := os.MkdirTemp("", "burner-testpoint-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	controllerBin = filepath.Join(dir, "burner")
	collectorBin = filepath.Join(dir, "burner-collector")
	for bin, pkg := range map[string]string{
		controllerBin: "github.com/albal/burner/cmd/burner",
		collectorBin:  "github.com/albal/burner/cmd/burner-collector",
	} {
		cmd := exec.Command(goTool(), "build", "-o", bin, pkg)
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "building %s: %v\n", pkg, err)
			os.RemoveAll(dir)
			os.Exit(1)
		}
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func goTool() string {
	if p := filepath.Join(runtime.GOROOT(), "bin", "go"); fileExists(p) {
		return p
	}
	return "go"
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// Collector is a running reference Collector process.
type Collector struct {
	URL string // base URL, as given to the controller in report_url=
	Dir string // where the Collector writes Reports
}

// StartCollector starts the reference Collector on a free local port. It is
// stopped when the test ends.
func StartCollector(t *testing.T) *Collector {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command(collectorBin, "-listen", "127.0.0.1:0", "-dir", dir)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting collector: %v", err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		if t.Failed() && stderr.Len() > 0 {
			t.Logf("collector stderr:\n%s", stderr.String())
		}
	})

	// The Collector announces its address as its first line of output.
	urlc := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			if u, ok := strings.CutPrefix(sc.Text(), "listening on "); ok {
				urlc <- u
				break
			}
		}
		for sc.Scan() { // keep draining
		}
	}()
	select {
	case u := <-urlc:
		return &Collector{URL: u, Dir: dir}
	case <-time.After(10 * time.Second):
		t.Fatalf("collector did not announce its address; stderr:\n%s", stderr.String())
		return nil
	}
}

// Report is one Report message as the Collector stored it. The fields tests
// commonly assert on are decoded; everything is available in Fields.
type Report struct {
	SchemaVersion int    `json:"schema_version"`
	Kind          string `json:"kind"`
	RunID         string `json:"run_id"`
	Verdict       string `json:"verdict"`

	Fields map[string]any `json:"-"` // the whole message
	File   string         `json:"-"` // where the Collector stored it
}

// Runs returns every Report the Collector has stored, grouped by Run ID, each
// Run's Reports in the order the Collector received them.
func (c *Collector) Runs(t *testing.T) map[string][]Report {
	t.Helper()
	runs := map[string][]Report{}
	runDirs, err := os.ReadDir(c.Dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, rd := range runDirs {
		if !rd.IsDir() {
			continue
		}
		files, err := filepath.Glob(filepath.Join(c.Dir, rd.Name(), "*.json"))
		if err != nil {
			t.Fatal(err)
		}
		sort.Strings(files)
		for _, f := range files {
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			var r Report
			if err := json.Unmarshal(data, &r); err != nil {
				t.Fatalf("%s: %v", f, err)
			}
			if err := json.Unmarshal(data, &r.Fields); err != nil {
				t.Fatalf("%s: %v", f, err)
			}
			r.File = f
			runs[rd.Name()] = append(runs[rd.Name()], r)
		}
	}
	return runs
}

// OnlyRun returns the Reports of the single Run the Collector has received,
// failing the test if there is not exactly one.
func (c *Collector) OnlyRun(t *testing.T) []Report {
	t.Helper()
	runs := c.Runs(t)
	if len(runs) != 1 {
		t.Fatalf("collector has %d Runs, want 1: %v", len(runs), runs)
	}
	for _, reports := range runs {
		return reports
	}
	return nil
}

// WaitForReport waits until the Collector has stored a Report of the given
// kind (from any Run) and returns the first one, failing the test after
// timeout.
func (c *Collector) WaitForReport(t *testing.T, kind string, timeout time.Duration) Report {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		for _, reports := range c.Runs(t) {
			for _, r := range reports {
				if r.Kind == kind {
					return r
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("Collector stored no %q Report within %v; Runs: %v", kind, timeout, c.Runs(t))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// RunVerdict is the Verdict the Collector holds for a Run: ABORT if it
// recorded a Heartbeat timeout, else the final Report's, else "" (none yet).
func (c *Collector) RunVerdict(t *testing.T, reports []Report) string {
	t.Helper()
	verdict := ""
	for _, r := range reports {
		switch r.Kind {
		case "timeout":
			return r.Verdict
		case "final":
			verdict = r.Verdict
		}
	}
	return verdict
}

// Machine is a fake machine: a directory standing in for the system-files root
// (/proc, /sys, ...) and a directory of stand-in tools that is put first on
// the controller's PATH.
type Machine struct {
	Root string
	Bin  string
	t    *testing.T

	flags []string // extra controller flags, e.g. shortened Heartbeat settings
}

// NewMachine creates a fake machine with an empty kernel command line and no
// tools installed.
func NewMachine(t *testing.T) *Machine {
	t.Helper()
	base := t.TempDir()
	m := &Machine{Root: filepath.Join(base, "root"), Bin: filepath.Join(base, "bin"), t: t}
	if err := os.MkdirAll(m.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	m.SetCmdline("BOOT_IMAGE=/vmlinuz")
	return m
}

// WriteFile writes a system file on the fake machine, e.g.
// WriteFile("/sys/class/dmi/id/product_serial", "ABC123\n").
func (m *Machine) WriteFile(path, content string) {
	m.t.Helper()
	p := filepath.Join(m.Root, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		m.t.Fatal(err)
	}
}

// SetCmdline sets the kernel command line (/proc/cmdline).
func (m *Machine) SetCmdline(cmdline string) {
	m.t.Helper()
	m.WriteFile("/proc/cmdline", cmdline+"\n")
}

// InstallTool puts a stand-in tool on the machine's PATH. script is a POSIX
// shell script body; see the StandIn* helpers for ready-made behaviours.
func (m *Machine) InstallTool(name, script string) {
	m.t.Helper()
	if err := os.WriteFile(filepath.Join(m.Bin, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		m.t.Fatal(err)
	}
}

// SetHeartbeat shortens the controller's Heartbeat interval and
// missed-Heartbeat timeout so tests need not wait the real 30 s / 90 s.
func (m *Machine) SetHeartbeat(interval, timeout time.Duration) {
	m.flags = append(m.flags, "-heartbeat-interval", interval.String(), "-heartbeat-timeout", timeout.String())
}

// SetCPUDuration shortens how long the controller expects the CPU stress
// tool to run.
func (m *Machine) SetCPUDuration(d time.Duration) {
	m.flags = append(m.flags, "-cpu-duration", d.String())
}

func (m *Machine) controllerCmd(ctx context.Context) *exec.Cmd {
	args := append([]string{"-root", m.Root}, m.flags...)
	cmd := exec.CommandContext(ctx, controllerBin, args...)
	cmd.Env = append(os.Environ(), "PATH="+m.Bin+string(os.PathListSeparator)+"/usr/bin:/bin")
	return cmd
}

// RunningController is a controller process started by StartController.
type RunningController struct {
	cmd *exec.Cmd
	out *bytes.Buffer
}

// StartController starts the controller against the fake machine without
// waiting for it. It is killed when the test ends.
func (m *Machine) StartController() *RunningController {
	m.t.Helper()
	cmd := m.controllerCmd(context.Background())
	// Own process group, so Kill also takes the controller's stand-in tools.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out := &bytes.Buffer{}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		m.t.Fatalf("starting controller: %v", err)
	}
	rc := &RunningController{cmd: cmd, out: out}
	m.t.Cleanup(func() {
		rc.Kill()
		if m.t.Failed() {
			m.t.Logf("controller output:\n%s", out.String())
		}
	})
	return rc
}

// Kill kills the controller as a crash or power loss would: no chance to
// send another Report.
func (rc *RunningController) Kill() {
	if rc.cmd.ProcessState == nil {
		syscall.Kill(-rc.cmd.Process.Pid, syscall.SIGKILL)
		rc.cmd.Wait()
	}
}

// Result is how the controller process ended.
type Result struct {
	ExitCode int
	Output   string // combined stdout and stderr
}

// RunController runs the controller binary against the fake machine and waits
// for it to exit (failing the test after timeout).
func (m *Machine) RunController(timeout time.Duration) Result {
	m.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := m.controllerCmd(ctx)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if ctx.Err() != nil {
		m.t.Fatalf("controller did not exit within %v; output:\n%s", timeout, out.String())
	}
	res := Result{Output: out.String()}
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		res.ExitCode = exit.ExitCode()
	case err != nil:
		m.t.Fatalf("running controller: %v", err)
	}
	return res
}
