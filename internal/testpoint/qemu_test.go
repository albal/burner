package testpoint

// Test point 2: the Stage B ISO and disk image booted in QEMU with OVMF UEFI firmware and
// Secure Boot enabled, reporting to a reference Collector on the host.
//
// These tests run only when BURNER_ISO and BURNER_IMG name them (see `make test-qemu`);
// they need qemu-system-x86_64, OVMF with Microsoft keys enrolled, xorriso and mtools.

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// OVMF firmware with Secure Boot and Microsoft's keys enrolled, as Debian and
// Ubuntu's ovmf package installs it. Override with OVMF_CODE and OVMF_VARS.
var (
	ovmfCode = envOr("OVMF_CODE", "/usr/share/OVMF/OVMF_CODE_4M.secboot.fd")
	ovmfVars = envOr("OVMF_VARS", "/usr/share/OVMF/OVMF_VARS_4M.ms.fd")
)

// A quick Run is about 10 minutes of tests; without KVM it is much slower.
const quickRunTimeout = 30 * time.Minute

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// Boot media for the images.
type media string

const (
	usbStick media = "usb"
	cdROM    media = "cd"
	sataDisk media = "sata"
	nvmeDisk media = "nvme"
)

// guestCollectorURL is the Collector's URL as the guest reaches it: QEMU's
// user-mode network maps 10.0.2.2 to the host's loopback.
func guestCollectorURL(c *Collector) string {
	return strings.Replace(c.URL, "127.0.0.1", "10.0.2.2", 1)
}

func TestQEMUQuickRunFromUSBWithSecureBoot(t *testing.T) {
	iso := requireQEMU(t)
	collector := StartCollector(t)
	img := isoWithCmdline(t, iso, "profile=quick report_url="+guestCollectorURL(collector))

	vm := bootQEMU(t, img, usbStick)

	final := collector.WaitForReport(t, "final", quickRunTimeout)
	reports := collector.OnlyRun(t)
	if got := countKind(reports, "started"); got != 1 {
		t.Errorf("%d started Reports, want 1", got)
	}
	if got := countKind(reports, "heartbeat"); got < 1 {
		t.Errorf("no Heartbeat Reports; Reports: %v", reports)
	}
	if final.Verdict != "PASS" {
		t.Errorf("final Verdict %q, want PASS; serial console:\n%s", final.Verdict, vm.serial())
	}
	if err := vm.waitExit(2 * time.Minute); err != nil {
		t.Errorf("the machine did not power off after the Run: %v", err)
	}
	vm.requireSecureBoot(t)
}

func TestQEMUKilledRunFromCDIsAbortedByCollector(t *testing.T) {
	iso := requireQEMU(t)
	collector := StartCollector(t)
	img := isoWithCmdline(t, iso, "profile=quick report_url="+guestCollectorURL(collector))

	vm := bootQEMU(t, img, cdROM)

	collector.WaitForReport(t, "heartbeat", 10*time.Minute)
	vm.requireSecureBoot(t)
	vm.kill()

	// quick misses 3 Heartbeats 30s apart before the Collector times it out.
	timeout := collector.WaitForReport(t, "timeout", 5*time.Minute)
	if timeout.Verdict != "ABORT" {
		t.Errorf("Collector timed the Run out as %q, want ABORT", timeout.Verdict)
	}
	if got := countKind(collector.OnlyRun(t), "final"); got != 0 {
		t.Errorf("%d final Reports from a killed Run, want 0", got)
	}
}

func TestQEMUInjectRunFromUSBWritesReportsToTheStick(t *testing.T) {
	iso := requireQEMU(t)
	requireTools(t, "mcopy")
	img := isoWithCmdline(t, iso, "profile=inject")
	requireInjectRunOnMedium(t, img, usbStick, 3)
}

func TestQEMUInjectRunFromDiskImageWritesReportsToTheDisk(t *testing.T) {
	disk := requireQEMUImage(t, "BURNER_IMG")
	requireTools(t, "mcopy", "mtype")
	for _, m := range []media{usbStick, sataDisk, nvmeDisk} {
		t.Run(string(m), func(t *testing.T) {
			img := diskWithCmdline(t, disk, "profile=inject")
			requireInjectRunOnMedium(t, img, m, 2)
		})
	}
}

// requireInjectRunOnMedium boots img, whose menu runs the inject Profile
// without a Collector, and checks the Reports left on its Report partition,
// GPT partition part.
func requireInjectRunOnMedium(t *testing.T, img string, m media, part int) {
	t.Helper()
	vm := bootQEMU(t, img, m)
	if err := vm.waitExit(10 * time.Minute); err != nil {
		t.Fatalf("the machine did not power off after the Run: %v", err)
	}
	vm.requireSecureBoot(t)

	reports := onlyRun(t, readRuns(t, reportPartition(t, img, part)))
	final := reports[len(reports)-1]
	if final.Kind != "final" {
		t.Fatalf("last Report on the stick is %q, want final; Reports: %v", final.Kind, reports)
	}
	if final.Verdict != "FAIL" {
		t.Errorf("final Verdict %q, want FAIL", final.Verdict)
	}
	assertJSON(t, final, "injected", true)
}

// reportPartition copies the files on the image's Report partition (GPT
// partition n) to a directory and returns it.
func reportPartition(t *testing.T, img string, n int) string {
	t.Helper()
	dir := t.TempDir()
	part := mtoolsPartition(t, img, n)
	if out, err := exec.Command("mcopy", "-s", "-n", "-i", part, "::/*", dir).CombinedOutput(); err != nil {
		t.Fatalf("copying the Report partition: %v\n%s", err, out)
	}
	return dir
}

// mtoolsPartition names GPT partition n of a disk image for mtools' -i.
func mtoolsPartition(t *testing.T, img string, n int) string {
	t.Helper()
	return img + "@@" + strconv.FormatInt(gptPartitionOffset(t, img, n), 10)
}

// gptPartitionOffset returns the byte offset of GPT partition n (from 1) in a
// disk image.
func gptPartitionOffset(t *testing.T, img string, n int) int64 {
	t.Helper()
	f, err := os.Open(img)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	const sector = 512
	hdr := make([]byte, 92)
	if _, err := f.ReadAt(hdr, sector); err != nil || string(hdr[:8]) != "EFI PART" {
		t.Fatalf("%s has no GPT", img)
	}
	entriesLBA := int64(binary.LittleEndian.Uint64(hdr[72:]))
	size := int64(binary.LittleEndian.Uint32(hdr[84:]))
	entry := make([]byte, size)
	if _, err := f.ReadAt(entry, entriesLBA*sector+int64(n-1)*size); err != nil {
		t.Fatal(err)
	}
	return int64(binary.LittleEndian.Uint64(entry[32:])) * sector
}

func requireTools(t *testing.T, tools ...string) {
	t.Helper()
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("%s not found: test point 2 needs it", tool)
		}
	}
}

func countKind(reports []Report, kind string) int {
	n := 0
	for _, r := range reports {
		if r.Kind == kind {
			n++
		}
	}
	return n
}

// requireQEMU returns the ISO under test, as requireQEMUImage does.
func requireQEMU(t *testing.T) string {
	t.Helper()
	iso := requireQEMUImage(t, "BURNER_ISO")
	requireTools(t, "xorriso")
	return iso
}

// requireQEMUImage returns the image that the environment variable env names,
// skipping the test unless it is set and failing it if QEMU or its firmware
// is missing.
func requireQEMUImage(t *testing.T, env string) string {
	t.Helper()
	image := os.Getenv(env)
	if image == "" {
		t.Skipf("%s not set; run `make test-qemu`", env)
	}
	requireTools(t, "qemu-system-x86_64")
	for _, f := range []string{image, ovmfCode, ovmfVars} {
		if !fileExists(f) {
			t.Fatalf("%s not found", f)
		}
	}
	return image
}

// diskWithCmdline is isoWithCmdline for the disk image, whose boot menu is a
// file on its ESP.
func diskWithCmdline(t *testing.T, disk, extra string) string {
	t.Helper()
	img := filepath.Join(t.TempDir(), "burner.img")
	copyFile(t, disk, img)

	const menu = "::/boot/grub/grub.cfg"
	esp := mtoolsPartition(t, img, 1)
	cfg, err := exec.Command("mtype", "-i", esp, menu).Output()
	if err != nil {
		t.Fatalf("reading the disk image's boot menu: %v", err)
	}
	patched := filepath.Join(t.TempDir(), "grub.cfg")
	if err := os.WriteFile(patched, []byte(patchMenu(t, string(cfg), extra)), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("mcopy", "-o", "-i", esp, patched, menu).CombinedOutput(); err != nil {
		t.Fatalf("replacing the disk image's boot menu: %v\n%s", err, out)
	}
	return img
}

// isoWithCmdline copies the ISO and adds kernel parameters to every boot
// menu entry, booting the first entry at once. Later parameters win, so extra
// may override an entry's own profile=.
//
// The menu's bytes are rewritten in place, at the same length, so every other
// byte of the copy (partition tables, El Torito catalog, ESP) is the ISO's.
func isoWithCmdline(t *testing.T, iso, extra string) string {
	t.Helper()
	img := filepath.Join(t.TempDir(), "burner.iso")
	copyFile(t, iso, img)

	const menu = "/boot/grub/grub.cfg"
	out, err := exec.Command("xorriso", "-indev", img, "-find", menu, "-exec", "report_lba", "--").Output()
	if err != nil {
		t.Fatalf("locating %s in the ISO: %v", menu, err)
	}
	// File data lba:  0 ,       37 ,        1 ,     1036 , '/boot/grub/grub.cfg'
	m := regexp.MustCompile(`File data lba:\s*\d+\s*,\s*(\d+)\s*,\s*\d+\s*,\s*(\d+)\s*,`).FindSubmatch(out)
	if m == nil {
		t.Fatalf("xorriso did not report where %s is:\n%s", menu, out)
	}
	lba, _ := strconv.ParseInt(string(m[1]), 10, 64)
	size, _ := strconv.Atoi(string(m[2]))

	f, err := os.OpenFile(img, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cfg := make([]byte, size)
	if _, err := f.ReadAt(cfg, lba*2048); err != nil {
		t.Fatal(err)
	}
	patched := patchMenu(t, string(cfg), extra)
	if len(patched)+2 > size {
		t.Fatalf("the patched menu is %d bytes, too long for the menu's %d:\n%s", len(patched), size, patched)
	}
	// Pad with a comment to the file's recorded length.
	patched += "#" + strings.Repeat(" ", size-len(patched)-2) + "\n"
	if _, err := f.WriteAt([]byte(patched), lba*2048); err != nil {
		t.Fatal(err)
	}
	return img
}

// patchMenu drops the menu's comments (to make room), boots the first entry
// at once and adds extra, with loglevel=6 so the kernel's Secure Boot message
// reaches the console, to the parameters every entry shares.
func patchMenu(t *testing.T, cfg, extra string) string {
	t.Helper()
	var lines []string
	found := false
	for _, line := range strings.Split(cfg, "\n") {
		switch {
		case strings.HasPrefix(line, "#"):
			continue
		case strings.HasPrefix(line, "set timeout="):
			line = "set timeout=0"
		case strings.HasPrefix(line, `set cmdline="`) && strings.HasSuffix(line, `"`):
			line = strings.TrimSuffix(line, `"`) + " loglevel=6 " + extra + `"`
			found = true
		}
		lines = append(lines, line)
	}
	if !found {
		t.Fatalf("the menu sets no cmdline variable:\n%s", cfg)
	}
	return strings.Join(lines, "\n")
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	src, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := os.Create(to)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
}

// vm is a QEMU guest booting an image.
type vm struct {
	cmd    *exec.Cmd
	log    string
	exited chan error
}

// bootQEMU boots img from the given medium on a UEFI machine with Secure
// Boot enforced. The guest is killed when the test ends.
func bootQEMU(t *testing.T, img string, m media) *vm {
	t.Helper()
	dir := t.TempDir()
	vars := filepath.Join(dir, "OVMF_VARS.fd")
	copyFile(t, ovmfVars, vars)
	v := &vm{log: filepath.Join(dir, "serial.log"), exited: make(chan error, 1)}

	args := []string{
		"-machine", "q35,smm=on",
		"-m", "2048", "-smp", "2",
		"-global", "driver=cfi.pflash01,property=secure,value=on",
		"-drive", "if=pflash,format=raw,unit=0,readonly=on,file=" + ovmfCode,
		"-drive", "if=pflash,format=raw,unit=1,file=" + vars,
		"-netdev", "user,id=net0", "-device", "virtio-net-pci,netdev=net0",
		"-display", "none", "-serial", "file:" + v.log,
		"-no-reboot",
	}
	if kvm() {
		args = append(args, "-accel", "kvm", "-cpu", "host")
	} else {
		t.Log("no usable /dev/kvm: QEMU emulates the CPU, which is slow")
		args = append(args, "-accel", "tcg", "-cpu", "max")
	}
	switch m {
	case usbStick:
		args = append(args, "-device", "qemu-xhci",
			"-drive", "if=none,id=boot,format=raw,file="+img,
			"-device", "usb-storage,drive=boot,bootindex=1")
	case cdROM:
		args = append(args,
			"-drive", "if=none,id=boot,media=cdrom,readonly=on,file="+img,
			"-device", "ide-cd,drive=boot,bus=ide.0,bootindex=1")
	case sataDisk:
		args = append(args,
			"-drive", "if=none,id=boot,format=raw,file="+img,
			"-device", "ide-hd,drive=boot,bus=ide.0,bootindex=1")
	case nvmeDisk:
		args = append(args,
			"-drive", "if=none,id=boot,format=raw,file="+img,
			"-device", "nvme,drive=boot,serial=burner,bootindex=1")
	}
	v.cmd = exec.Command("qemu-system-x86_64", args...)
	var stderr bytes.Buffer
	v.cmd.Stderr = &stderr
	if err := v.cmd.Start(); err != nil {
		t.Fatalf("starting QEMU: %v", err)
	}
	go func() { v.exited <- v.cmd.Wait() }()
	t.Cleanup(func() {
		v.kill()
		if t.Failed() {
			t.Logf("QEMU stderr:\n%s\nserial console (last 6000 bytes):\n%s", stderr.String(), tail(v.serial(), 6000))
		}
	})
	return v
}

func kvm() bool {
	f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

func (v *vm) serial() string {
	data, _ := os.ReadFile(v.log)
	return string(data)
}

func (v *vm) kill() {
	v.cmd.Process.Kill()
}

// waitExit waits for the guest to end QEMU, as poweroff does.
func (v *vm) waitExit(timeout time.Duration) error {
	select {
	case err := <-v.exited:
		v.exited <- err
		return nil
	case <-time.After(timeout):
		return os.ErrDeadlineExceeded
	}
}

// requireSecureBoot fails the test unless the kernel reported booting with
// Secure Boot enforced: Debian's kernel locks itself down when it does.
func (v *vm) requireSecureBoot(t *testing.T) {
	t.Helper()
	if s := v.serial(); !strings.Contains(s, "Kernel is locked down from EFI Secure Boot") {
		t.Errorf("the kernel did not report lockdown from Secure Boot; serial console:\n%s", tail(s, 4000))
	}
}

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}
