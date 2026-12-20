# Specification: Multi-Media Bootable CPU & Memory Diagnostic Suite (PXE / USB / CD-ROM) called Burner by TSEW

**Document Version:** 1.0

**Target Domain:** Pre-boot hardware verification for PCs, workstations, and servers (repair shops, refurbishers, QA labs, and stability engineers)

---

## 1. Scope & Design Goals

Build a single, reproducible diagnostic image capable of booting from **PXE**, **USB**, and **CD-ROM/DVD** to run **deterministic RAM fault tests** and **multi-core CPU stress/compute verification** without requiring an installed host OS.

### Non-Goals / Explicit Limitations

* **Deep GPU stress testing** is out of scope for the core pre-boot image (vendor driver stacks and power-state scaling require OS-level benches).
* **Legacy 16-bit DOS-only hardware** is not a primary target; focus on UEFI x86-64 (with optional legacy BIOS/CSM compatibility where practical) and ARM64 UEFI where supported.

---

## 2. Boot & Media Requirements

### 2.1 Supported Boot Transports

* **PXE (Network):** DHCP + TFTP (and optional HTTP/iPXE) serving a signed Network Bootstrap Program (NBP), kernel/initramfs, and config profiles.
* **USB Mass Storage:** GPT/FAT32 EFI System Partition (ESP) for UEFI boot, with optional hybrid MBR/ISO layout for legacy BIOS targets.
* **CD-ROM / Optical:** ISO-9660 with El Torito boot catalog supporting UEFI and (if needed) BIOS emulation.

### 2.2 Firmware & Security

* Support **UEFI x86-64** (and **ARM64 UEFI/ACPI** as a secondary target).
* Support **Secure Boot** via shim/signed EFI binaries; provide a documented fallback path for unsigned custom builds.
* Expose kernel/bootloader parameters for headless/serial consoles (`console=ttyS0`, `earlycon`) and automated flags (`nosmp`, `nospdcrc`, `autotest`, `duration=`).

---

## 3. System Architecture (Dual-Stage Recommended)

Because bare-metal RAM testers and multi-threaded CPU/SIMD stress engines have conflicting memory-map needs, use a **boot menu** that loads one of two payloads:

1. **Stage A — Bare-Metal Memory Engine (Memtest86+-class):**
* Runs directly on hardware with minimal firmware interference to map physical address ranges, SPD/SMBus metadata, and NUMA nodes.


2. **Stage B — Minimal Live Linux Diagnostic Initramfs (BusyBox/Alpine-class):**
* Loads into RAM (supports PXE/USB/CD-ROM without needing a writable disk) to run multi-core CPU compute/math tests, telemetry polling, and log export.



---

## 4. Functional Requirements

### 4.1 Memory Diagnostic Engine

* **Algorithms:** Moving inversions, walking ones/zeros, modulo/stride patterns, bus/burst stress, bit-fade checks, and optional/configurable Rowhammer-style tests.
* **Topology & Addressing:**
* Multi-core / parallel NUMA-aware execution (with options for sequential, round-robin, and single-core pinning).
* Explicit handling/reporting of hybrid cores (P-cores/E-cores) and SMT siblings.
* Address-range filtering and ECC/EDAC error counter reporting where exposed.


* **SPD / Metadata:** Read and validate SPD CRC/checksums where accessible; flag corrupt SPD without silently masking RAM faults.

### 4.2 CPU Stress & Verification Engine

* **Workloads:**
* Integer/ALU throughput and cache-coherency tests.
* Floating-point / SIMD vector stress (SSE/AVX/AVX2/AVX-512 or NEON/SVE) with deterministic checksum/residue verification (detecting silent math corruption, not just heat).
* Mixed CPU + L2/L3 + memory-controller load profiles.


* **Thermals & Throttling:**
* Poll core/package temperatures, frequency/MHz, and thermal/power limit throttling flags at configurable intervals (e.g., 1–5 s).
* Configurable abort thresholds (e.g., emergency stop on critical TJMax).



### 4.3 Automation, UI & Reporting

* **Modes:** Interactive TUI/GUI for technicians + unattended/scripted mode for PXE/production lanes.
* **Exit Criteria:** Clear `PASS` / `FAIL` / `ABORT` status with error counts, first-failing physical/virtual address (when available), and elapsed runtime.
* **Artifact Export:**
* Save structured logs (`JSON` + human-readable `.txt`/`.html` summary) to a designated USB partition, or upload via HTTP/syslog/TFTP over PXE.
* Include SMBIOS/DMI hardware inventory (board, BIOS version, CPU ID, DIMM slots/serials where readable).



---

## 5. Non-Functional Requirements

* **Determinism & Reproducibility:** Pin exact tool versions, kernel config, and checksums (`SHA-256`) per release tag.
* **Footprint:** Keep Stage A small enough for legacy TFTP limits; keep Stage B lean enough to leave ample free RAM for cache/controller tests.
* **Safety:** Warn before running sustained max-power/AVX profiles on laptops, unverified VRMs, or thermal-paste-dry units; support stepped ramp-up profiles.

---

## 6. Build, Test & Release Pipeline

1. **Source & Config Control:** Store bootloader menus, PXE templates, initramfs scripts, and test profiles in Git.
2. **Artifact Generation:** Produce `diag-suite-<ver>.iso` (hybrid USB/CD) and `pxe-bundle-<ver>.tar.gz` (EFI NBP, kernel, initramfs, Stage A binary, sample `pxelinux.cfg`/iPXE script).
3. **Hardware Matrix Validation:** Smoke-test on at least one Intel, one AMD, and (if targeted) one ARM64 UEFI system across all three boot transports, verifying log export and error-injection reporting.

---

## 7. Acceptance Criteria (Definition of Done)

* Boots cleanly from **PXE**, **USB**, and **CD-ROM** on a UEFI x86-64 test target without manual patching.
* Completes at least 1 full RAM pass and 1 timed CPU stress profile, returning a non-zero exit/fail state on injected/simulated errors.
* Writes a timestamped hardware + result report containing DMI/CPU/RAM summary and pass/fail counters.

If you're targeting a specific fleet (e.g., air-gapped PXE lab, legacy BIOS machines, or automated JSON ingestion into an asset DB), share those constraints and I can tighten the PXE/config and schema sections.
