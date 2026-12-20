# Specification: Burner by TSEW — Bootable CPU & Memory Diagnostic Suite (PXE / USB / CD-ROM)

**Document Version:** 2.0

**Target Domain:** Pre-boot hardware verification for PCs, workstations, and servers (repair shops, refurbishers, QA labs, and stability engineers)

**Primary v1 user:** Unattended PXE production lanes. Technician (USB/bench) use is supported but secondary.

Capitalised domain terms (Stage, Run, Pass, Verdict, Profile, Report, Heartbeat, Collector, Injected Run) are defined in [`GLOSSARY.md`](./GLOSSARY.md). Architectural decisions are recorded in [`docs/adr/`](./docs/adr/).

---

## 1. Scope & Design Goals

Build a single, reproducible diagnostic image capable of booting from **PXE**, **USB**, and **CD-ROM/DVD** to run **deterministic RAM fault tests** and **multi-core CPU stress/compute verification** without requiring an installed host OS, and to deliver a machine-readable **Report** with a single **Verdict** per **Run**.

Burner assembles proven, open-source test engines; its own code is the controller, the Profiles and the Report ([ADR-0001](./docs/adr/0001-assemble-proven-engines.md)).

### v1 Scope

* **UEFI x86-64 only.**

### Non-Goals / Explicit Limitations (v1)

* **ARM64 UEFI** — later. Memtest86+ does not support ARM64; the only alternative is proprietary.
* **Legacy BIOS/CSM** — later.
* **Deep GPU stress testing** — out of scope (vendor driver stacks and power-state scaling require OS-level benches).
* **Interactive TUI/GUI** — later. v1 technicians get a boot menu and a read-only progress screen.
* **Collector dashboard or database** — out of scope; Burner defines the Collector contract and ships a minimal reference Collector only.
* **Syslog / TFTP report upload** — dropped; HTTP only.

### Licensing

Burner is open source under **GPL-2.0-or-later**. Every release offers corresponding source for all bundled GPL components (Linux, Memtest86+, BusyBox, etc.).

---

## 2. Boot & Media Requirements

### 2.1 Supported Boot Transports

* **PXE (Network):** DHCP + TFTP (and optional HTTP/iPXE) serving the signed boot chain, kernel/initramfs, and Profiles.
* **USB Mass Storage:** GPT/FAT32 EFI System Partition (ESP), plus a writable partition for Reports.
* **CD-ROM / Optical:** ISO-9660 with El Torito boot catalog (UEFI).

### 2.2 Firmware & Secure Boot

* **Stage B** boots under Secure Boot using **Debian's Microsoft-signed shim, GRUB and kernel** with a Burner-built initramfs ([ADR-0003](./docs/adr/0003-debian-signed-boot-chain-for-stage-b.md)). Burner signs nothing itself.
* **Stage A** (unsigned upstream Memtest86+) **requires Secure Boot disabled**; the boot menu says so.
* Under Secure Boot, kernel lockdown blocks raw MSR access: throttle flags are reported as **unknown**, never guessed. Temperatures via hwmon remain available.

### 2.3 Kernel Command-Line Parameters (Stage B)

| Parameter       | Purpose                                                                 |
| --------------- | ----------------------------------------------------------------------- |
| `profile=`      | Name of the Profile to run (built-in or served over PXE).               |
| `report_url=`   | Collector base URL. Absent → Reports go to the USB Report partition only. |
| `report_ca=`    | Optional CA certificate path/URL; enables HTTPS to the Collector.       |
| `report_dir=`   | Where the USB Report partition is mounted (default `/mnt/burner-reports`); used only without `report_url=`. See [docs/usb-reports.md](./docs/usb-reports.md). |
| `console=`, `earlycon` | Headless / serial consoles.                                      |

The PRD v1 ad-hoc flags (`autotest`, `duration=`, `nosmp`, `nospdcrc`) are replaced by Profile settings.

---

## 3. System Architecture (Two Stages)

A **boot menu** loads exactly one **Stage** per boot:

1. **Stage A — Bare-Metal Memory Engine:** upstream **Memtest86+**, unmodified, pinned version. Technician use only: results are on-screen and are not exported.
2. **Stage B — Live Linux Diagnostic Environment:** Debian-based kernel + Burner initramfs, loaded entirely into RAM. Runs CPU verification, **RAM verification from Linux**, telemetry, and Report delivery. This is the only Stage used on the unattended line ([ADR-0002](./docs/adr/0002-unattended-ram-testing-in-stage-b.md)); it cannot test the memory the kernel itself occupies (~1–2% of RAM).

### 3.1 Controller

Burner's controller is a **single static Go binary** in the Stage B initramfs. It reads the Profile, orchestrates the test tools, polls telemetry, applies Verdict rules, and delivers Reports.

---

## 4. Functional Requirements

### 4.1 Memory Verification

* **Stage A:** Memtest86+ algorithms as shipped (moving inversions, walking ones/zeros, modulo/stride, bit-fade, etc.).
* **Stage B:** Linux-side memory verification (e.g. `stressapptest`, `memtester`) over as much free RAM as the Profile requests, contributing to the single Run Verdict.
* ECC/EDAC corrected and uncorrected error counters reported where exposed.
* SPD: read and validate checksums where accessible; flag corrupt SPD without masking RAM faults.

### 4.2 CPU Stress & Verification

* **Engines:** `stress-ng --verify` and `stressapptest` (no tools whose licences restrict redistribution).
* **Workloads:** integer/ALU and cache-coherency; FP/SIMD (SSE/AVX/AVX2/AVX-512) with result verification to detect silent math corruption; mixed CPU + cache + memory-controller load.
* **Telemetry:** core/package temperature, frequency, and throttle flags (where not blocked by lockdown) at the Profile's polling interval.

### 4.3 Profiles

* A **Profile** is a named, versioned **TOML** file in Git defining tests, durations, abort thresholds, Verdict rules, heartbeat settings, end-of-Run action, and safety behaviour.
* Built into the image; a PXE server may serve its own.
* **Built-in Profiles:**

| Profile    | Approx. duration | Purpose                                  |
| ---------- | ---------------- | ---------------------------------------- |
| `quick`    | ~10 min          | Fast CPU + RAM screen                    |
| `standard` | ~1 h             | Default lane check                       |
| `burn-in`  | 8 h+             | Extended stability                       |
| `inject`   | short            | Test-only; produces an **Injected Run**  |

### 4.4 Verdict Rules

| Condition                                                                 | Verdict                  |
| ------------------------------------------------------------------------- | ------------------------ |
| Any verification mismatch (CPU or RAM) or any uncorrected memory error    | `FAIL`                   |
| Corrected ECC errors above the Profile threshold (**default 0**)          | `FAIL`                   |
| Thermal throttling without reaching the critical threshold                | `PASS` with warning      |
| Critical temperature, operator stop, or power/network loss mid-Run        | `ABORT`                  |
| Kernel panic / hang (no `final` Report)                                   | `ABORT`, set by the Collector on Heartbeat timeout |

### 4.5 Safety

* On the unattended line, safety is a **Profile rule**, not a prompt.
* If the hardware inventory identifies a **laptop** (SMBIOS chassis type or battery present), heavy profiles (e.g. AVX) automatically use a **stepped ramp-up**; a Profile may disable this or instead `ABORT`.
* Technician Profiles also display an on-screen warning.

### 4.6 Error Injection

* A Profile `inject=` setting makes the controller treat one verification result as a mismatch, exercising the full detection → `FAIL` → Report path.
* Reports from such Runs carry `injected: true`.

---

## 5. Reporting & Collector

### 5.1 Report Messages

Each Run has a unique **Run ID** and is tied to the machine by **SMBIOS system UUID + serial**. Reports are versioned JSON (`schema_version` from day one) and sent as:

1. **`started`** — at boot, with the full hardware inventory (SMBIOS/DMI: board, BIOS version, CPU ID, DIMM slots/serials where readable) and the Profile name/version.
2. **Heartbeat** — every **30 s** (Profile-configurable), with telemetry and progress.
3. **`final`** — Verdict, error counts, first failing address where available, elapsed time, warnings.

The Collector gives a Run an `ABORT` Verdict after **3 missed Heartbeats**.

### 5.2 Delivery

* **PXE:** HTTP POST to `report_url`. Plain HTTP by default on the lane's own network; HTTPS when `report_ca=` is given.
* **USB:** JSON + human-readable summary written to the USB Report partition ([docs/usb-reports.md](./docs/usb-reports.md)).
* **Delivery failure:** retry with backoff for **10 minutes**, then halt with a full-screen, colour-coded Verdict and Run ID. (The Collector will already have timed the Run out as `ABORT`.)

### 5.3 End-of-Run Action

Set by the Profile: `poweroff` (**default**), `reboot`, or `halt` (show Verdict).

### 5.4 Collector Contract

Burner documents the Collector HTTP endpoints and JSON schema, and ships a **minimal reference Collector** that writes Reports to disk. It is used by the hardware matrix and as an integration example. The Collector must sit on the lane's own network.

---

## 6. Non-Functional Requirements

* **Reproducibility:** Stage B built in a container from a pinned **snapshot.debian.org** date; pinned Memtest86+ release; pinned tool versions. Byte-for-byte reproducibility is a goal, not a v1 gate.
* **Footprint:** Stage B lean enough to leave ample free RAM for memory and cache/controller tests.

---

## 7. Build, Test & Release Pipeline

1. **Source & Config Control:** Bootloader menus, PXE templates, initramfs build, controller source, and Profiles in Git.
2. **Artifacts per release:** `burner-<ver>.iso` (USB/CD), `burner-pxe-<ver>.tar.gz` (signed boot chain, kernel, initramfs, Stage A binary, sample iPXE/GRUB config), and `SHA256SUMS`, plus corresponding GPL source.
3. **Hardware Matrix Validation:** At least one Intel and one AMD UEFI x86-64 system across all three boot transports, using the reference Collector, verifying Report delivery and the `inject` Profile.

---

## 8. Acceptance Criteria (Definition of Done)

* Boots cleanly from **PXE**, **USB**, and **CD-ROM** on a UEFI x86-64 test target without manual patching, with Secure Boot on (Stage B) and off (Stage A).
* A `quick` Run completes at least 1 full RAM Pass and 1 timed CPU stress profile and delivers `started`, Heartbeat and `final` Reports to the reference Collector.
* An `inject` Run yields a `FAIL` Verdict with `injected: true`.
* A Run killed mid-way is marked `ABORT` by the reference Collector after Heartbeat timeout.
* Reports contain the DMI/CPU/RAM inventory, counters, and Verdict.
