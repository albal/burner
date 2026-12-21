# SPD EEPROM reading and checksum/CRC validation on Linux (issue #3)

Sources: linux `drivers/i2c/i2c-smbus.c` (`i2c_register_spd`), `drivers/misc/eeprom/ee1004.c`,
`drivers/hwmon/spd5118.c`, `drivers/i2c/busses/i2c-i801.c`/`i2c-piix4.c` (checked at v6.12 = Debian trixie
kernel, and master), i2c-tools `eeprom/decode-dimms` (git.kernel.org), JEDEC SPD layouts (JESD21-C annexes,
JESD400-5).

## 1. How SPD becomes visible in sysfs

1. SMBus host driver must be loaded: **`i2c_i801`** (Intel PCH) or **`i2c_piix4`** (AMD FCH). Both call
   `i2c_register_spd()` in 6.12 (i801 only when the bus is not muxed).
2. `i2c_register_spd()` auto-instantiates SPD clients using SMBIOS Type 17:
   - only if **all populated slots have the same memory type**, else logs
     `Different memory types mixed, not instantiating SPD`;
   - only **1–8 slots** (addresses 0x50–0x57); servers with >8 slots/muxes get nothing automatically;
   - device name by DMI memory type: DDR/DDR2/DDR3/LPDDR1-3 → `spd` (at24 driver);
     DDR4/LPDDR4 → `ee1004`; DDR5/LPDDR5 → `spd5118`; other → `Memory type 0x%02x not supported yet`.
   - Newer kernels (master, after 6.12) skip DDR5 instantiation when the BIOS has set SMBus **SPD Write
     Disable** (`i2c_register_spd_write_disable`) because spd5118 must write the page register.
   - Success log line: `Successfully instantiated SPD at 0x50`.
3. Driver module must be loaded (`at24`, `ee1004`, `spd5118`) — initramfs needs these + `i2c_i801`/`i2c_piix4`.
4. Manual fallback: `echo ee1004 0x50 > /sys/bus/i2c/devices/i2c-N/new_device`.

## 2. sysfs paths / file formats

Device dirs: `/sys/bus/i2c/devices/<bus>-<addr4hex>/` e.g. `/sys/bus/i2c/devices/0-0050/`.
- `name` → `spd\n`, `ee1004\n` or `spd5118\n` (decode-dimms filters on exactly `eeprom`, `spd`, `ee1004`).
- `eeprom` → **binary**, read-only 0444 (all three expose it: at24 natively; ee1004 and spd5118 via
  nvmem with `.compat = true`). Sizes: `spd` (DDR3) 256 B; `ee1004` (DDR4) **512 B**; `spd5118` (DDR5)
  **1024 B**. Also `/sys/bus/nvmem/devices/<bus>-<addr>/nvmem` for nvmem-based drivers.
- Driver dirs: `/sys/bus/i2c/drivers/{at24,ee1004,spd5118}/<bus>-<addr>` symlinks.
- spd5118 also registers a hwmon (`name` = `spd5118`, `temp1_input` = DIMM temperature, m°C);
  DDR4 thermal sensors use `jc42` at 0x18–0x1F.
Fixture tree:
```
sys/bus/i2c/devices/0-0050/name     "ee1004\n"
sys/bus/i2c/devices/0-0050/eeprom   <512 bytes>
sys/bus/i2c/devices/0-0052/name     "ee1004\n"
sys/bus/i2c/devices/0-0052/eeprom   <512 bytes, CRC corrupted>
```
Reads can fail with EIO/ENXIO/ETIMEDOUT on a flaky bus → report `unreadable`, never `bad`.

## 3. Checksum / CRC algorithms

DRAM type = **byte 2** (JEDEC key byte): 0x07 DDR, 0x08 DDR2, 0x0B DDR3, **0x0C DDR4**,
0x0E DDR4E, 0x0F LPDDR3, 0x10 LPDDR4, 0x11 LPDDR4X, **0x12 DDR5**, 0x13 LPDDR5, 0x15 LPDDR5X.
(Soldered LPDDR usually has no readable SPD at all.) (decode-dimms rule: `byte[2] < 9` ⇒ legacy checksum, else CRC.)

CRC-16 used by DDR3/DDR4/DDR5 = CRC-16/XMODEM: poly 0x1021, init 0x0000, no reflection, no xorout.
Check value: CRC("123456789") = **0x31C3**; CRC(126 × 0x00) = 0x0000; CRC(126 × 0xFF) = 0x1DA3.
Stored **little-endian**: LSB at the lower address.
```go
func crc16(b []byte) uint16 { var c uint16
  for _, x := range b { c ^= uint16(x) << 8
    for i := 0; i < 8; i++ { if c&0x8000 != 0 { c = c<<1 ^ 0x1021 } else { c <<= 1 } } }
  return c }
```

| Type | Covered bytes | Stored at | Notes |
|---|---|---|---|
| SDR/DDR/DDR2 | 0–62, 8-bit sum mod 256 | byte 63 | "EEPROM Checksum of bytes 0-62" |
| DDR3 | 0–125 (byte0 bit7=0) or 0–116 (bit7=1) | 126 (LSB), 127 (MSB) | |
| DDR4 | block 0: 0–125 | 126, 127 | base config |
| DDR4 | block 1: 128–253 | 254, 255 | module-specific; bytes 256–511 (mfr data at 320–383) have **no CRC** |
| DDR5 | 0–509 | 510, 511 | whole base config block |

Identity fields inside SPD (to join SPD to SMBIOS Type 17 slot by serial):
- DDR3: mfr ID 117–118, serial 122–125, part number 128–145 (ASCII).
- DDR4: mfr ID 320–321, location 322, date 323–324 (BCD year, week), **serial 325–328**, part 329–348.
- DDR5: mfr ID 512–513, location 514, date 515–516, **serial 517–520**, part 521–550.
Firmware usually puts the 4 serial bytes as hex in Type 17 Serial Number (e.g. bytes `4A 1B 2C 3D` →
`4A1B2C3D`), but not always; fall back to i2c address order (0x50+n ≈ slot n, unreliable).

## 4. decode-dimms (i2c-tools) behaviour — informative only
- Scans `/sys/bus/i2c/drivers/{eeprom,at24,ee1004}`; **does not handle DDR5/spd5118** for decoding.
- Prints e.g. `EEPROM CRC of bytes 0-125                        OK (0x1A2B)` or on mismatch
  `Bad\n(found 0x1A2B, calculated 0x3C4D)`; DDR4 block 1: `EEPROM CRC of bytes 128-253`.
  Legacy: `EEPROM Checksum of bytes 0-62`.
- **Without `-c`, DIMMs with a bad checksum/CRC are silently dropped** from output
  (`splice(@dimm, ...)`); with none found: `No EEPROM found, try loading the eeprom, at24 or ee1004 module`.
  ⇒ Don't use decode-dimms; compute in Go.

## 5. Pragmatic "SPD checksum bad" detection (recommended)

For each `/sys/bus/i2c/devices/*/name` ∈ {spd, ee1004, spd5118}:
1. Read `eeprom`. Error or short read → `spd: {status: "unreadable", error}`.
2. All 0xFF or all 0x00 → `unreadable` (no device/blank), not `bad`.
3. Select algorithm by byte 2 (fallback by driver name: spd→DDR3/legacy, ee1004→DDR4, spd5118→DDR5).
4. Compute; `ok` or `bad` with `{found:"0x1A2B", calculated:"0x3C4D", block:"0-125"}`. DDR4: bad if
   either block fails (report per block).
5. No SPD devices at all → SPD absent from the Report (`spd_accessible: false`), not an error.
6. Per issue #3, **bad SPD is a Report flag/warning only; it never changes the Verdict** and must not mask
   RAM test results.

Fixture recipe for a corrupt SPD: take a valid 512-byte DDR4 image, flip one byte in 0–125 (or set
byte 126 = byte126 ^ 0xFF). Valid minimal synthetic DDR4 image: bytes[0]=0x23, [1]=0x11, [2]=0x0C,
[3]=0x02, rest of 0–125 anything, then write crc16(bytes[0:126]) LE to 126–127 and crc16(bytes[128:254])
LE to 254–255.
