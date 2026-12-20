# Telemetry: temperatures, frequency, throttling, lockdown, battery (issues #4, #7, #8)

Sources: linux `Documentation/hwmon/sysfs-interface.rst`, `Documentation/hwmon/k10temp.rst`,
`drivers/hwmon/coretemp.c`, `drivers/thermal/intel/therm_throt.c` (moved from arch/x86/kernel/cpu/mce/ in
5.x), `arch/x86/kernel/msr.c`, `arch/x86/include/asm/msr-index.h`, `security/lockdown/lockdown.c`,
`Documentation/ABI/testing/sysfs-class-power`. Checked against torvalds master (Dec 2026); Debian trixie = 6.12.

## 1. hwmon temperatures
- Enumerate `/sys/class/hwmon/hwmon*/` (symlinks; numbering is NOT stable across boots — identify by `name`).
- `name` → chip name + `\n`: **`coretemp`** (Intel), **`k10temp`** (AMD), also `acpitz` (ACPI zone), `nvme`,
  `pch_*`, `spd5118`/`jc42` (DIMMs), `nct6775`/`it87` (Super-I/O), `amdgpu`, `zenpower` (out-of-tree).
- `tempN_input`: **millidegrees Celsius**, signed integer text, e.g. `45000\n` = 45.0 °C.
- `tempN_crit` (m°C), `tempN_max` (m°C), `tempN_crit_alarm` (0/1), `tempN_label` (text). All optional.
- Reads can return errors (EAGAIN/ENODATA/EIO) for an offline sensor — treat as missing sample.

coretemp (one hwmon device per package):
- `temp1_label` = `Package id 0`; `temp2..` = `Core 0`, `Core 1`, ... (`Core %u` = core id, may have gaps).
- `tempN_crit` = **TjMax** (e.g. `100000`), `tempN_max` = TCC activation target, `tempN_crit_alarm` =
  Critical Temperature log bit from IA32_THERM_STATUS.
k10temp (AMD):
- `temp1_input` label `Tctl` (control temp; may carry offset on some parts), `temp2` `Tdie` only on CPUs with
  an offset, `temp3..temp10` = `Tccd1..Tccd8`. `temp1_max` = 70000 typical; `temp1_crit`/`crit_hyst` only if
  BIOS enabled HTC (older families); **Zen parts usually have no `temp1_crit`** ⇒ critical threshold must come
  from the Profile.
Modules `coretemp`/`k10temp` are `=m` in Debian: initramfs must load them.

Fixture example:
```
sys/class/hwmon/hwmon2/name          "coretemp\n"
sys/class/hwmon/hwmon2/temp1_label   "Package id 0\n"
sys/class/hwmon/hwmon2/temp1_input   "52000\n"
sys/class/hwmon/hwmon2/temp1_crit    "100000\n"
sys/class/hwmon/hwmon2/temp2_label   "Core 0\n"
sys/class/hwmon/hwmon2/temp2_input   "50000\n"
```
(In the fake machine `hwmonN` can be a plain dir instead of a symlink.)

## 2. CPU frequency
- `/sys/devices/system/cpu/cpu<N>/cpufreq/scaling_cur_freq` → **kHz**, e.g. `3600000\n` (0444).
  Same files under `/sys/devices/system/cpu/cpufreq/policy<N>/`. `cpuinfo_cur_freq` is root-only (0400) and
  absent with intel_pstate. Also `cpuinfo_min_freq`, `cpuinfo_max_freq`, `scaling_max_freq` (kHz).
- No cpufreq driver (VMs, some BIOS settings) ⇒ directory absent; fallback `/proc/cpuinfo` `cpu MHz\t\t: 3600.000`.
- Online CPUs: `/sys/devices/system/cpu/online` e.g. `0-11\n` (range list `0-3,6,8-11`).

## 3. Throttling detection

### 3a. thermal_throttle sysfs (Intel only, no MSR access needed)
`/sys/devices/system/cpu/cpu<N>/thermal_throttle/`:
- always: `core_throttle_count`, `core_throttle_max_time_ms`, `core_throttle_total_time_ms`
- if CPU has PTS (package thermal status): `package_throttle_count`, `package_throttle_max_time_ms`,
  `package_throttle_total_time_ms`
- if PLN and `int_pln_enable` (boot param): `core_power_limit_count`, `package_power_limit_count`
Format `%lu\n`. Counts are incremented by the kernel's thermal interrupt (PROCHOT/thermal status bit 0
transitions). Created only when Intel thermal monitoring is enabled (`therm_throt_en`, Intel CPUs with
ACPI+ACC/TM features; log: `CPU0: Thermal monitoring enabled (TM1|TM2)`). **Absent on AMD** and usually in VMs.
Kernel log on throttle: `CPU3: Core temperature is above threshold, cpu clock is throttled (total events = 12)`
and `CPU3: Core temperature/speed normal (total events = 12)` (also "Package").
**These are kernel-internal counters exposed via sysfs; kernel lockdown does not affect them.**
Throttle detection: delta of `core_throttle_count`/`package_throttle_count` between samples > 0.

### 3b. Raw MSRs via /dev/cpu/<N>/msr (module `msr`)
- `pread(fd, buf, 8, offset=MSR_number)` → 8 bytes little-endian u64. Requires CAP_SYS_RAWIO (root) to open.
- `IA32_THERM_STATUS` = **0x19C** (per core), `IA32_PACKAGE_THERM_STATUS` = **0x1B1**,
  `MSR_TEMPERATURE_TARGET` = 0x1A2 (bits 23:16 = TjMax °C).
- Bits (Intel SDM): 0 Thermal status (currently throttling/PROCHOT), 1 Thermal status **log** (sticky,
  write-0-to-clear — **the kernel's thermal interrupt handler clears it**, so userspace may miss it),
  2/3 PROCHOT#/FORCEPR# event / log, 4/5 Critical temperature status / log, 6/7 threshold#1, 8/9 threshold#2,
  10/11 power limitation status / log, 22:16 digital readout = degrees **below TjMax**, 31 reading valid.
- AMD has no equivalent architectural MSR (HTC status is in PCI config space) ⇒ throttle flag `unknown`.

### 3c. Lockdown vs MSR — IMPORTANT discrepancy with PRD §2.2 / ADR-0003
In `arch/x86/kernel/msr.c` only **`msr_write()`** and the **`X86_IOC_WRMSR_REGS`** ioctl call
`security_locked_down(LOCKDOWN_MSR)`. **`msr_read()` has no lockdown check**; `msr_open()` only checks
CAP_SYS_RAWIO. So under Secure-Boot lockdown (integrity or confidentiality) **reading 0x19C/0x1B1 still works**;
only writes (e.g. clearing log bits) are blocked (`Lockdown: <comm>: raw MSR access is restricted; see man kernel_lockdown.7`).
The PRD/ADR statement "lockdown blocks raw MSR access ⇒ throttle flags unknown" is only true for writes.
Issue #4 nonetheless *requires* "lockdown fixture ⇒ `unknown` throttle flags". Implementers should follow the
ticket, but the coordinator may want to raise this with the user (throttle detection via 3a works on Intel
with lockdown on; AMD genuinely has no source).

Practical rule matching the spec: throttle = `unknown` if lockdown ≠ none (per spec) OR no source available
(no thermal_throttle dir and no readable MSR, e.g. AMD/VM); otherwise `true/false` from counter deltas.

## 4. /sys/kernel/security/lockdown
- Requires securityfs mounted: `mount -t securityfs securityfs /sys/kernel/security` (initramfs must do this).
- Format: the three levels space-separated, the active one in brackets, newline-terminated:
  - `[none] integrity confidentiality\n`
  - `none [integrity] confidentiality\n`  ← Debian kernel booted with Secure Boot on
  - `none integrity [confidentiality]\n`
- File absent ⇒ lockdown LSM not built/enabled or securityfs not mounted ⇒ treat as `none`? Safer: treat
  "absent" as unknown-lockdown but not locked; document the choice.
- Writable by root to *raise* the level only. Kernel param `lockdown=integrity|confidentiality`.
- Under lockdown also blocked: /dev/mem, /dev/kmem, /dev/port (so `memtester -p`/`dmidecode --no-sysfs` fail),
  iopl/ioperm, unsigned modules, kexec of unsigned images, debugfs (partially), /proc/kcore (confidentiality).

## 5. Battery / laptop detection: /sys/class/power_supply
- Each supply `/sys/class/power_supply/<name>/` (e.g. `BAT0`, `BAT1`, `AC`, `ACAD`, `ADP1`, `hid-...-battery`).
- `type` → one of `Battery`, `UPS`, `Mains`, `USB`, `Wireless` (+`\n`).
- `present` → `1`/`0`; "If the property does not exist, the battery is considered to be present."
- `scope` (optional) → `System`, `Device`, `Unknown`. **Peripheral batteries (Bluetooth/USB HID mice,
  keyboards, UPS-less gadgets) report `scope = Device` — exclude them.**
- `status` → `Unknown`, `Charging`, `Discharging`, `Not charging`, `Full`; `capacity` → percent.
- Mains: `online` → `1`/`0` (on AC power?).
- ACPI batteries need module `battery` (and `ac`) — `=m` in Debian; load them in the initramfs or laptop
  detection silently fails.
Rule: laptop if chassis_type ∈ laptop set (smbios.md) OR ∃ supply with `type == Battery` AND
`present != 0` AND `scope != Device`.

Fixtures:
```
# laptop
sys/class/power_supply/BAT0/type     "Battery\n"
sys/class/power_supply/BAT0/present  "1\n"
sys/class/power_supply/BAT0/status   "Discharging\n"
sys/class/power_supply/AC/type       "Mains\n"
sys/class/power_supply/AC/online     "1\n"
# desktop with a wireless mouse (must NOT count as laptop)
sys/class/power_supply/hid-00:1f:20:aa:bb:cc-battery/type   "Battery\n"
sys/class/power_supply/hid-00:1f:20:aa:bb:cc-battery/scope  "Device\n"
```
