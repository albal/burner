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
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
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

// CollectorOption configures a reference Collector started by StartCollector.
type CollectorOption func(*collectorConfig)

type collectorConfig struct {
	listen string
	tls    *TLSFiles
}

// OnAddress makes the Collector listen on addr (host:port) instead of a free
// port, e.g. to bring a Collector up where a controller is already retrying.
func OnAddress(addr string) CollectorOption {
	return func(c *collectorConfig) { c.listen = addr }
}

// WithTLS makes the Collector serve HTTPS with the given certificate and key.
func WithTLS(files TLSFiles) CollectorOption {
	return func(c *collectorConfig) { c.tls = &files }
}

// StartCollector starts the reference Collector, by default on a free local
// port. It is stopped when the test ends.
func StartCollector(t *testing.T, opts ...CollectorOption) *Collector {
	t.Helper()
	cfg := collectorConfig{listen: "127.0.0.1:0"}
	for _, o := range opts {
		o(&cfg)
	}
	dir := t.TempDir()
	args := []string{"-listen", cfg.listen, "-dir", dir}
	if cfg.tls != nil {
		args = append(args, "-tls-cert", cfg.tls.CertFile, "-tls-key", cfg.tls.KeyFile)
	}
	cmd := exec.Command(collectorBin, args...)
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
		close(urlc) // the Collector exited without announcing an address
	}()
	select {
	case u, ok := <-urlc:
		if !ok {
			cmd.Wait()
			t.Fatalf("collector exited before announcing its address; stderr:\n%s", stderr.String())
		}
		return &Collector{URL: u, Dir: dir}
	case <-time.After(10 * time.Second):
		t.Fatalf("collector did not announce its address; stderr:\n%s", stderr.String())
		return nil
	}
}

// UnusedAddress returns a local host:port that nothing is listening on, for a
// Collector that is unavailable (or not available yet).
func UnusedAddress(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

// Report is one Report message as the Collector stored it. The fields tests
// commonly assert on are decoded; everything is available in Fields.
type Report struct {
	SchemaVersion int    `json:"schema_version"`
	Kind          string `json:"kind"`
	RunID         string `json:"run_id"`
	Verdict       string `json:"verdict"`
	Machine       struct {
		SystemUUID string `json:"system_uuid"`
		Serial     string `json:"serial"`
	} `json:"machine"`

	Fields map[string]any `json:"-"` // the whole message
	File   string         `json:"-"` // where the Collector stored it
}

// Runs returns every Report the Collector has stored, grouped by Run ID, each
// Run's Reports in the order the Collector received them.
func (c *Collector) Runs(t *testing.T) map[string][]Report {
	t.Helper()
	return readRuns(t, c.Dir)
}

// readRuns reads Reports stored the way the Collector stores them: one
// directory per Run ID holding numbered <seq>-<kind>.json files.
func readRuns(t *testing.T, dir string) map[string][]Report {
	t.Helper()
	runs := map[string][]Report{}
	runDirs, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, rd := range runDirs {
		if !rd.IsDir() {
			continue
		}
		files, err := filepath.Glob(filepath.Join(dir, rd.Name(), "*.json"))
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
	return onlyRun(t, c.Runs(t))
}

func onlyRun(t *testing.T, runs map[string][]Report) []Report {
	t.Helper()
	if len(runs) != 1 {
		t.Fatalf("%d Runs stored, want 1: %v", len(runs), runs)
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
	Root    string
	Bin     string
	actions string // log written by the end-of-Run action stand-ins
	calls   string // log written by stand-ins that record their calls
	t       *testing.T
}

// NewMachine creates a fake machine with an empty kernel command line, 4 GiB
// of free RAM in /proc/meminfo, no EDAC, the end-of-Run action stand-ins
// (poweroff, reboot, halt) and passing RAM tool stand-ins (stressapptest,
// memtester) installed. Tests replace any of these as they need.
func NewMachine(t *testing.T) *Machine {
	t.Helper()
	base := t.TempDir()
	m := &Machine{
		Root:    filepath.Join(base, "root"),
		Bin:     filepath.Join(base, "bin"),
		actions: filepath.Join(base, "end-of-run-actions"),
		calls:   filepath.Join(base, "tool-calls"),
		t:       t,
	}
	if err := os.MkdirAll(m.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	m.SetCmdline("BOOT_IMAGE=/vmlinuz")
	m.SetFreeRAM(4096)
	for _, action := range []string{"poweroff", "reboot", "halt"} {
		m.InstallTool(action, StandInEndOfRunAction())
	}
	m.InstallTool("stressapptest", StandInStressapptestPass())
	m.InstallTool("memtester", StandInMemtesterPass())
	return m
}

// SetFreeRAM writes a /proc/meminfo whose MemAvailable is mb MiB.
func (m *Machine) SetFreeRAM(mb int) {
	m.t.Helper()
	m.WriteFile("/proc/meminfo", fmt.Sprintf(
		"MemTotal:       %8d kB\nMemFree:        %8d kB\nMemAvailable:   %8d kB\nBuffers:            2048 kB\n",
		2*mb*1024, mb*1024-4096, mb*1024))
}

// EDAC is one EDAC memory controller's error counters, as Linux exposes them
// under /sys/devices/system/edac/mc/mc<N>/.
type EDAC struct {
	Corrected, Uncorrected int
}

func edacDir(mc int) string { return fmt.Sprintf("/sys/devices/system/edac/mc/mc%d", mc) }

// SetEDAC exposes EDAC memory controller mc with the given counters, as a
// machine with ECC RAM and an EDAC driver loaded does. A new Machine has no
// EDAC.
func (m *Machine) SetEDAC(mc int, c EDAC) {
	m.t.Helper()
	dir := edacDir(mc)
	m.WriteFile(dir+"/mc_name", fmt.Sprintf("Skylake Socket#0 IMC#%d\n", mc))
	m.WriteFile(dir+"/ce_count", fmt.Sprintf("%d\n", c.Corrected))
	m.WriteFile(dir+"/ue_count", fmt.Sprintf("%d\n", c.Uncorrected))
	m.WriteFile(dir+"/ce_noinfo_count", "0\n")
	m.WriteFile(dir+"/ue_noinfo_count", "0\n")
	m.WriteFile(dir+"/dimm0/dimm_label", fmt.Sprintf("CPU_SrcID#0_MC#%d_Chan#0_DIMM#0\n", mc))
	m.WriteFile(dir+"/dimm0/dimm_location", "channel 0 slot 0 \n")
	m.WriteFile(dir+"/dimm0/dimm_ce_count", fmt.Sprintf("%d\n", c.Corrected))
	m.WriteFile(dir+"/dimm0/dimm_ue_count", fmt.Sprintf("%d\n", c.Uncorrected))
}

// SetEDACScript returns shell commands that change EDAC memory controller
// mc's counters (set up by SetEDAC) to c. Prefix a stand-in tool with it to
// make errors occur during a Run.
func (m *Machine) SetEDACScript(mc int, c EDAC) string {
	dir := filepath.Join(m.Root, filepath.FromSlash(edacDir(mc)))
	return fmt.Sprintf("echo %d > '%s/ce_count'\necho %d > '%s/ue_count'\necho %d > '%s/dimm0/dimm_ce_count'\necho %d > '%s/dimm0/dimm_ue_count'\n",
		c.Corrected, dir, c.Uncorrected, dir, c.Corrected, dir, c.Uncorrected, dir)
}

// ToolCalls returns the calls of a stand-in tool that records them (see
// StandInStressapptestPass and friends), in order, each as its arguments
// joined by spaces.
func (m *Machine) ToolCalls(name string) []string {
	m.t.Helper()
	data, err := os.ReadFile(m.calls)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		m.t.Fatal(err)
	}
	var calls []string
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSuffix(line, "\n")
		if args, ok := strings.CutPrefix(line, name+" "); ok {
			calls = append(calls, args)
		} else if line == name {
			calls = append(calls, "")
		}
	}
	return calls
}

// EndOfRunActions returns the end-of-Run actions the controller took, in
// order, as recorded by StandInEndOfRunAction: the command name followed by
// any arguments, e.g. "poweroff".
func (m *Machine) EndOfRunActions() []string {
	m.t.Helper()
	data, err := os.ReadFile(m.actions)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		m.t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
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

// Result is how the controller process ended.
type Result struct {
	ExitCode int
	Output   string // combined stdout and stderr (stdout is the console)
	Console  string // stdout alone: what the machine's screen showed
}

// RunController runs the controller binary against the fake machine and waits
// for it to exit (failing the test after timeout). args are extra
// command-line flags for the controller.
func (m *Machine) RunController(timeout time.Duration, args ...string) Result {
	m.t.Helper()
	return m.StartController(timeout, args...).Wait()
}

// Controller is a controller process started by StartController.
type Controller struct {
	m      *Machine
	cmd    *exec.Cmd
	out    *syncBuffer // stdout and stderr
	stdout *syncBuffer
	ctx    context.Context
	cancel context.CancelFunc
	err    error
	done   chan struct{}
}

// StartController starts the controller binary against the fake machine
// without waiting for it; call Wait for its Result. It is killed after
// timeout.
func (m *Machine) StartController(timeout time.Duration, args ...string) *Controller {
	m.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	cmd := exec.CommandContext(ctx, controllerBin, append([]string{"-root", m.Root}, args...)...)
	// Own process group, so Kill also takes the controller's stand-in tools.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.Env = append(os.Environ(),
		"PATH="+m.Bin+string(os.PathListSeparator)+"/usr/bin:/bin",
		"BURNER_TESTPOINT_ACTIONS="+m.actions,
		"BURNER_TESTPOINT_CALLS="+m.calls,
	)
	out, stdout := &syncBuffer{}, &syncBuffer{}
	cmd.Stdout, cmd.Stderr = io.MultiWriter(out, stdout), out
	if err := cmd.Start(); err != nil {
		cancel()
		m.t.Fatalf("starting controller: %v", err)
	}
	c := &Controller{m: m, cmd: cmd, out: out, stdout: stdout, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	go func() { c.err = cmd.Wait(); close(c.done) }()
	m.t.Cleanup(func() { cancel(); <-c.done })
	return c
}

// Kill kills the controller and its tools, as a crash or power loss would:
// no chance to send another Report.
func (c *Controller) Kill() {
	syscall.Kill(-c.cmd.Process.Pid, syscall.SIGKILL)
	<-c.done
}

// Signal sends sig to the controller process only (not its tools), as an
// operator or init would, e.g. syscall.SIGTERM for an operator stop.
func (c *Controller) Signal(sig syscall.Signal) {
	c.m.t.Helper()
	if err := syscall.Kill(c.cmd.Process.Pid, sig); err != nil {
		c.m.t.Fatalf("signalling controller: %v", err)
	}
}

// Wait waits for the controller to exit and returns how it ended.
func (c *Controller) Wait() Result {
	c.m.t.Helper()
	<-c.done
	defer c.cancel()
	if c.ctx.Err() != nil {
		c.m.t.Fatalf("controller did not exit in time; output:\n%s", c.out.String())
	}
	res := Result{Output: c.out.String(), Console: c.stdout.String()}
	var exit *exec.ExitError
	switch {
	case errors.As(c.err, &exit):
		res.ExitCode = exit.ExitCode()
	case c.err != nil:
		c.m.t.Fatalf("running controller: %v", c.err)
	}
	return res
}

// syncBuffer is a bytes.Buffer safe for the concurrent writes of a process's
// stdout and stderr copiers.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// DefaultReportPartition is where the controller looks for the USB Report
// partition when the kernel command line has no report_dir=.
const DefaultReportPartition = "/mnt/burner-reports"

// ReportPartition is a fixture directory standing in for the USB Report
// partition, mounted on the fake machine.
type ReportPartition struct {
	Dir string // the directory on the test host
}

// MountReportPartition creates an empty Report partition on the fake machine
// at its machine path (e.g. DefaultReportPartition).
func (m *Machine) MountReportPartition(path string) *ReportPartition {
	m.t.Helper()
	dir := filepath.Join(m.Root, filepath.FromSlash(path))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		m.t.Fatal(err)
	}
	return &ReportPartition{Dir: dir}
}

// OnlyRun returns the JSON Reports of the single Run on the partition, in the
// order they were written, failing the test if there is not exactly one Run.
func (p *ReportPartition) OnlyRun(t *testing.T) []Report {
	t.Helper()
	return onlyRun(t, readRuns(t, p.Dir))
}

// Summary returns the human-readable summary of a Run on the partition.
func (p *ReportPartition) Summary(t *testing.T, runID string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(p.Dir, runID, "summary.txt"))
	if err != nil {
		t.Fatalf("reading the Run's summary: %v", err)
	}
	return string(data)
}
