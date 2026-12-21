# SMBIOS / DMI identity and inventory on Linux (for issue #3, #8)

Sources: linux `drivers/firmware/dmi-id.c`, `drivers/firmware/dmi_scan.c`,
`Documentation/ABI/testing/sysfs-firmware-dmi-entries`, DMTF DSP0134 (SMBIOS spec),
dmidecode output conventions.

## 1. /sys/class/dmi/id/* (simple string attributes)

`/sys/class/dmi/id` is a symlink to `/sys/devices/virtual/dmi/id`. Every file is ONE line:
the value followed by `\n` (`scnprintf("%s\n")`). Strip the trailing newline.

| File | Mode | SMBIOS source |
|---|---|---|
| bios_vendor, bios_version, bios_date | 0444 | Type 0 |
| bios_release (e.g. `5.17`), ec_firmware_release | 0444 | Type 0 (formatted `%u.%u`; absent if both bytes 0xFF) |
| sys_vendor, product_name, product_version, product_sku, product_family | 0444 | Type 1 |
| **product_serial** | **0400 (root only)** | Type 1 |
| **product_uuid** | **0400 (root only)** | Type 1 offset 0x08 |
| board_vendor, board_name, board_version, board_asset_tag | 0444 | Type 2 |
| **board_serial** | **0400** | Type 2 |
| chassis_vendor, chassis_version, chassis_asset_tag | 0444 | Type 3 |
| **chassis_type** | 0444 | Type 3 offset 0x05 |
| **chassis_serial** | **0400** | Type 3 |
| modalias | 0444 | composite, e.g. `dmi:bvnLENOVO:bvrN2HET63W(1.46):...:ct10:cvrNone:` |

Facts that matter for parsers/fixtures:
- **A file is only created if the kernel captured that field** (`ADD_DMI_ATTR` is
  `if (dmi_get_system_info(field))`). Missing file == field absent. Don't treat ENOENT as an error.
- Strings that are **empty or only spaces** become `""` in the kernel (`dmi_string_nosave`), so a file
  can contain just `\n`. Report as absent.
- Non-root readers get EACCES on serial/uuid files. The controller runs as root in initramfs; in tests the
  fixture files are ordinary files.
- **product_uuid** format: lowercase, 36 chars, `%pUl` (first three fields little-endian, SMBIOS ≥ 2.6) e.g.
  `4c4c4544-0042-3510-8052-b4c04f333432`. Kernel **omits the attribute entirely if the UUID is all 0x00 or all
  0xFF** (unset firmware UUID). Matches `dmidecode -s system-uuid` except dmidecode prints UPPERCASE.
- **chassis_type** is the decimal number with the lock bit masked off (`*d & 0x7F`), e.g. `10\n`.
- Vendor placeholder strings are common and are NOT empty to the kernel: `To Be Filled By O.E.M.`,
  `Default string`, `System Serial Number`, `Not Specified`, `0123456789`, `None`, `Not Applicable`,
  `0`, `00000000`. Report them verbatim (the spec says "not guessed"), optionally flag `placeholder: true`.

Example fixture tree (desktop):
```
sys/class/dmi/id/sys_vendor        -> "Dell Inc.\n"
sys/class/dmi/id/product_name      -> "OptiPlex 7070\n"
sys/class/dmi/id/product_serial    -> "5B2RQ23\n"
sys/class/dmi/id/product_uuid      -> "4c4c4544-0042-3210-8052-b5c04f525132\n"
sys/class/dmi/id/board_vendor      -> "Dell Inc.\n"
sys/class/dmi/id/board_name        -> "0YNVJG\n"
sys/class/dmi/id/board_version     -> "A00\n"
sys/class/dmi/id/board_serial      -> "/5B2RQ23/CNWS20099J00RH/\n"
sys/class/dmi/id/bios_vendor       -> "Dell Inc.\n"
sys/class/dmi/id/bios_version      -> "1.21.0\n"
sys/class/dmi/id/bios_date         -> "08/15/2023\n"
sys/class/dmi/id/chassis_type      -> "3\n"
```
Laptop fixture: `chassis_type` -> `10\n`, plus a battery (see telemetry.md §power_supply).
QEMU/VMs typically report `chassis_type` = `1` (Other).

## 2. Chassis type codes (DSP0134 Table "System Enclosure or Chassis Types")

| Dec | Hex | Meaning | Laptop? |
|---|---|---|---|
| 1 | 01 | Other | |
| 2 | 02 | Unknown | |
| 3 | 03 | Desktop | |
| 4 | 04 | Low Profile Desktop | |
| 5 | 05 | Pizza Box | |
| 6 | 06 | Mini Tower | |
| 7 | 07 | Tower | |
| **8** | 08 | **Portable** | yes |
| **9** | 09 | **Laptop** | yes |
| **10** | 0A | **Notebook** | yes |
| 11 | 0B | Hand Held | (portable, battery) |
| 12 | 0C | Docking Station | |
| 13 | 0D | All in One | |
| **14** | 0E | **Sub Notebook** | yes |
| 15 | 0F | Space-saving | |
| 16 | 10 | Lunch Box | |
| 17 | 11 | Main Server Chassis | |
| 18 | 12 | Expansion Chassis | |
| 19 | 13 | SubChassis | |
| 20 | 14 | Bus Expansion Chassis | |
| 21 | 15 | Peripheral Chassis | |
| 22 | 16 | RAID Chassis | |
| 23 | 17 | Rack Mount Chassis | |
| 24 | 18 | Sealed-case PC | |
| 25 | 19 | Multi-system chassis | |
| 26 | 1A | Compact PCI | |
| 27 | 1B | Advanced TCA | |
| 28 | 1C | Blade | |
| 29 | 1D | Blade Enclosure | |
| **30** | 1E | **Tablet** | battery-powered |
| **31** | 1F | **Convertible** | yes (laptop/tablet) |
| **32** | 20 | **Detachable** | yes |
| 33 | 21 | IoT Gateway | |
| 34 | 22 | Embedded PC | |
| 35 | 23 | Mini PC | |
| 36 | 24 | Stick PC | |

systemd-hostnamed's mapping (de-facto convention): laptop = 8, 9, 10, 14; tablet = 30;
convertible = 31, 32. Recommended Burner "laptop" set: **{8, 9, 10, 14, 30, 31, 32}** (optionally 11),
OR any present system battery (telemetry.md). Unknown/Other (1, 2) must not imply desktop — rely on battery.

## 3. DIMM slots and serials: SMBIOS Type 17 (Memory Device)

/sys/class/dmi/id has no DIMM info. Options, in order of preference for a Go controller:

### 3a. Raw table: /sys/firmware/dmi/tables/
- `smbios_entry_point` (0400): 32-bit `_SM_` (SMBIOS 2.x, 31 bytes) or 64-bit `_SM3_` (SMBIOS 3.x, 24 bytes) EPS.
  Version: `_SM_` bytes 6,7 (major,minor); `_SM3_` bytes 7,8,9 (major,minor,docrev).
- `DMI` (0400): the concatenated structure table. Always present when the kernel found SMBIOS
  (CONFIG_DMI_SYSFS not required for these two files; they're from dmi_scan.c).
- `dmidecode` itself reads these two files ("Getting SMBIOS data from sysfs.").
- Fixture: store binary blobs. Simplest for tests is the per-entry format below.

### 3b. Per-entry: /sys/firmware/dmi/entries/T-N/ (needs CONFIG_DMI_SYSFS / module `dmi-sysfs`; Debian: `=m`)
Directory per structure, named `<type>-<instance>` (e.g. `17-0`, `17-1`). Files:
`type`, `instance`, `position`, `handle`, `length` (decimal text), and `raw` (binary: formatted area +
string-set + the two terminating NULs). Type 17 entries are `/sys/firmware/dmi/entries/17-*/raw`.

### Structure parsing rules (both forms)
- Header: byte 0 type, byte 1 length (formatted area), bytes 2–3 handle (LE).
- Strings follow the formatted area: NUL-terminated, set ends with an extra NUL (`\0\0`).
  A string field holds a 1-based index; **0 = no string** (dmidecode prints `Not Specified`);
  an index past the set = dmidecode `<BAD INDEX>`.
- Table walk: next structure = after the double NUL. Stop at type 127 (End-of-Table).

### Type 17 offsets (DSP0134 §7.18), little-endian
| Off | Size | Field |
|---|---|---|
| 0x04 | WORD | Physical Memory Array handle |
| 0x06 | WORD | Memory Error Information handle (0xFFFE none) |
| 0x08 | WORD | Total width (bits) |
| 0x0A | WORD | Data width (bits) (Total > Data ⇒ ECC lines present) |
| 0x0C | WORD | **Size**: 0 = **no module installed**; 0xFFFF = unknown; bit15=1 ⇒ value in KB else MB; 0x7FFF ⇒ use Extended Size |
| 0x0E | BYTE | Form factor (0x09 DIMM, 0x0D SODIMM, ...) |
| 0x0F | BYTE | Device set |
| 0x10 | STR | **Device Locator** (slot silk-screen, e.g. `DIMM_A1`, `ChannelA-DIMM0`) |
| 0x11 | STR | **Bank Locator** (e.g. `BANK 0`, `P0 CHANNEL A`) |
| 0x12 | BYTE | Memory type: 0x18 DDR3, 0x1A DDR4, 0x1E LPDDR4, 0x22 DDR5, 0x23 LPDDR5 (0x12 DDR, 0x13 DDR2, 0x1B/1C/1D LPDDR/2/3) |
| 0x13 | WORD | Type detail bitfield |
| 0x15 | WORD | Speed MT/s (0xFFFF ⇒ Extended Speed at 0x54) |
| 0x17 | STR | **Manufacturer** |
| 0x18 | STR | **Serial Number** |
| 0x19 | STR | Asset Tag |
| 0x1A | STR | **Part Number** (often space-padded) |
| 0x1B | BYTE | Attributes; bits 3:0 = rank (0 unknown) |
| 0x1C | DWORD | Extended Size (MB), valid when Size = 0x7FFF |
| 0x20 | WORD | Configured memory speed MT/s |
(Linux's own `save_mem_devices` uses exactly the Size rules above: 0 → empty slot.)

Empty slots still have a Type 17 entry (Size 0); firmware often fills strings with `NO DIMM`,
`Not Specified`, `Unknown`, `[Empty]`, or serial `00000000`. Report a slot with `populated: false`
and omit serial. Report serials verbatim; trim trailing spaces (part numbers are space-padded).

### dmidecode -t 17 output format (for stand-in scripts / cross-checks)
```
# dmidecode 3.4
Getting SMBIOS data from sysfs.
SMBIOS 3.2.0 present.

Handle 0x0040, DMI type 17, 84 bytes
Memory Device
	Array Handle: 0x003F
	Error Information Handle: Not Provided
	Total Width: 64 bits
	Data Width: 64 bits
	Size: 16 GB
	Form Factor: DIMM
	Set: None
	Locator: DIMM_A1
	Bank Locator: BANK 0
	Type: DDR4
	Type Detail: Synchronous Unbuffered (Unregistered)
	Speed: 2666 MT/s
	Manufacturer: Samsung
	Serial Number: 4A1B2C3D
	Asset Tag: Not Specified
	Part Number: M378A2K43CB1-CTD
	Rank: 2
	Configured Memory Speed: 2666 MT/s

Handle 0x0041, DMI type 17, 84 bytes
Memory Device
	...
	Size: No Module Installed
	Form Factor: Unknown
	Locator: DIMM_A2
	Bank Locator: BANK 1
	Type: Unknown
	...
	Serial Number: Not Specified
```
Lines are TAB-indented; `Key: Value`. Newer dmidecode prints `Speed: 2666 MT/s` (older `MHz`).
dmidecode `-s system-uuid`/`system-serial-number`/`baseboard-product-name`/`bios-version` print bare values.
Recommendation: parse the raw table in Go (no dependency on dmidecode being in the initramfs).

## 4. CPU identity

### /proc/cpuinfo (one block per logical CPU, blank-line separated; `key<TABs>: value`)
```
processor	: 0
vendor_id	: GenuineIntel
cpu family	: 6
model		: 158
model name	: Intel(R) Core(TM) i7-8700 CPU @ 3.20GHz
stepping	: 10
microcode	: 0xf4
cpu MHz		: 3200.000
cache size	: 12288 KB
physical id	: 0
siblings	: 12
core id		: 0
cpu cores	: 6
apicid		: 0
flags		: fpu vme de pse tsc msr pae mce cx8 apic ... sse sse2 ... ssse3 ... sse4_1 sse4_2 ... avx ... avx2 ... avx512f avx512dq ...
...
```
Split on the first `:` and trim spaces/tabs. Key names contain spaces (`cpu family`, `model name`).
AMD: `vendor_id : AuthenticAMD`, e.g. Ryzen 5 3600 = family 23, model 113, stepping 0.
SIMD capability flags: `sse`, `sse2`, `pni` (= SSE3), `ssse3`, `sse4_1`, `sse4_2`, `avx`, `avx2`, `fma`,
`avx512f` (+ `avx512bw`, `avx512vl`, `avx512_vnni`, ...). Count sockets = distinct `physical id`.

### "CPU ID" (as dmidecode/SMBIOS shows it)
SMBIOS Type 4 offset 0x08 = 8-byte Processor ID = CPUID.1:EAX (signature) then CPUID.1:EDX.
dmidecode: `ID: EA 06 09 00 FF FB EB BF` and `Signature: Type 0, Family 6, Model 158, Stepping 10`.
Recompute signature (EAX) from /proc/cpuinfo:
```
basefam = fam if fam < 0xF else 0xF ; extfam = 0 if fam < 0xF else fam - 0xF
basemod = model & 0xF ; extmod = model >> 4   (ext model used when fam == 6 or fam >= 0xF)
eax = stepping | basemod<<4 | basefam<<8 | extmod<<16 | extfam<<20
```
Examples: i7-8700 (6/158/10) → `0x000906EA`; Ryzen 5 3600 (23/113/0) → `0x00870F10`.
Suggested Report field: `cpu: {vendor, model_name, family, model, stepping, signature:"0x906EA", microcode, sockets, cores, threads, flags_simd:[...]}`.
