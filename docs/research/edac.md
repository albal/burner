# EDAC (ECC error counters) sysfs layout (issue #6)

Sources: linux `Documentation/admin-guide/RAS/main.rst` (EDAC section),
`Documentation/ABI/testing/sysfs-devices-edac`.

## Layout
```
/sys/devices/system/edac/          (also reachable as /sys/bus/edac/devices/...)
└── mc/
    ├── mc0/
    │   ├── ce_count            total corrected errors on this MC (decimal + "\n")
    │   ├── ce_noinfo_count     CEs that could not be attributed to a DIMM/csrow
    │   ├── ue_count            total uncorrected errors
    │   ├── ue_noinfo_count
    │   ├── mc_name             e.g. "Skylake Socket#0 IMC#0", "F19h_M10h", "ghes_edac", "ie31200"
    │   ├── size_mb             MB managed by this MC
    │   ├── seconds_since_reset
    │   ├── reset_counters      write-only: echo any value → zeroes all counters
    │   ├── max_location        e.g. "channel 2 slot 1 "
    │   ├── sdram_scrub_rate    (optional, rw)
    │   ├── dimm0/              when MC identifies modules (modern Intel/AMD, ghes)
    │   │   ├── dimm_ce_count
    │   │   ├── dimm_ue_count
    │   │   ├── dimm_label      rw; e.g. "CPU_SrcID#0_MC#0_Chan#0_DIMM#0" (skx/i10nm),
    │   │   │                   "<BankLocator> <DeviceLocator>" from SMBIOS (ghes_edac),
    │   │   │                   default "mc#0channel#0slot#0"-style
    │   │   ├── dimm_location   e.g. "channel 0 slot 0 " (trailing space possible — trim)
    │   │   ├── dimm_mem_type   e.g. "Registered-DDR4", "Unbuffered-DDR5"
    │   │   ├── dimm_dev_type   "x4", "x8", ...
    │   │   ├── dimm_edac_mode  e.g. "SECDED", "S4ECD4ED", "Unknown"
    │   │   └── size            MB
    │   ├── rank0/ ...          same files, used when the MC can't identify a DIMM (csrow-based)
    │   └── csrow0/             legacy API: ce_count, ue_count, ch0_ce_count, ch0_dimm_label, ...
    └── mc1/ ...
```
All counters are unsigned decimal text followed by `\n` (e.g. `0\n`). Counters are cumulative since
boot (or since last `reset_counters`). Per-DIMM files exist on any kernel Debian ships; the `csrowN`
legacy dirs may or may not be present depending on the driver — don't depend on them.

Kernel log lines (dmesg) when errors occur, e.g.:
`EDAC MC0: 1 CE memory read error on CPU_SrcID#0_MC#0_Chan#1_DIMM#0 (channel:1 slot:0 page:0x12345 offset:0x0 grain:32 syndrome:0x0 ...)`
(older form: `EDAC MC0: CE page 0x283, offset 0xce0, grain 8, syndrome 0x6ec3, row 0, channel 1 "DIMM_B1": amd76x_edac`).
Module params: `/sys/module/edac_core/parameters/edac_mc_panic_on_ue`, `edac_mc_log_ce`, `edac_mc_log_ue`,
`edac_mc_poll_msec`.

## Facts that drive Report semantics
- **No EDAC ≠ no errors.** If `/sys/devices/system/edac/mc` is missing or has no `mc*` dirs, ECC counters
  are "not exposed" (non-ECC RAM, ECC disabled in BIOS, no driver for this chipset, driver not loaded).
  Client-platform drivers (`ie31200_edac`, `igen6_edac`) refuse to load when ECC is disabled.
  Report `ecc: {exposed: false}` — never `ce: 0`.
- Drivers must be in the initramfs and loaded: Intel server `skx_edac`/`i10nm_edac`/`sb_edac`, AMD
  `amd64_edac`, client `ie31200_edac`/`igen6_edac`, firmware-first `ghes_edac`.
- **UEs frequently never reach the counter**: a UE in consumed memory raises a machine check that panics
  the kernel (or `edac_mc_panic_on_ue=1`), so the Run ends with no `final` → Collector Heartbeat timeout
  → `ABORT`. A non-zero `ue_count` that is readable ⇒ `FAIL`.
- Use **baseline + delta**: read all counters at Run start and at each Heartbeat/end; report
  `corrected = end - start` (and raw totals). Alternatively write `reset_counters` at start. Errors logged
  between boot and Run start also matter for a lane check — report the baseline too.
- Sum per-MC `ce_count`/`ue_count` (they already include `*_noinfo_count` and per-DIMM counts — do not
  add DIMM counts on top). Use `dimmN/dimm_ce_count` + `dimm_label` only for attribution.
- Verdict rule (PRD §4.4): any UE ⇒ `FAIL`; CE delta > Profile threshold (default 0) ⇒ `FAIL`.

## Fixtures for issue #6 test cases
```
sys/devices/system/edac/mc/mc0/mc_name            "Skylake Socket#0 IMC#0\n"
sys/devices/system/edac/mc/mc0/ce_count           "0\n"    # case: 0 corrected
sys/devices/system/edac/mc/mc0/ue_count           "0\n"
sys/devices/system/edac/mc/mc0/ce_noinfo_count    "0\n"
sys/devices/system/edac/mc/mc0/ue_noinfo_count    "0\n"
sys/devices/system/edac/mc/mc0/dimm0/dimm_label   "CPU_SrcID#0_MC#0_Chan#0_DIMM#0\n"
sys/devices/system/edac/mc/mc0/dimm0/dimm_ce_count "0\n"
sys/devices/system/edac/mc/mc0/dimm0/dimm_ue_count "0\n"
sys/devices/system/edac/mc/mc0/dimm0/dimm_location "channel 0 slot 0 \n"
```
Cases: `ce_count 1` with default threshold (→ FAIL), `ce_count 1` with raised threshold (→ PASS),
`ue_count 1` (→ FAIL). Because counters are deltas, the fake machine must be able to change a fixture
file mid-Run (e.g. baseline 0, then 1) — or tests assume baseline read at start sees the fixture value
as already "during Run"; decide and document which.
