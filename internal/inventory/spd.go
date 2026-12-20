package inventory

import (
	"fmt"
	"path"
	"strings"

	"github.com/albal/burner/internal/report"
	"github.com/albal/burner/internal/sysroot"
)

// spdDeviceNames are the I2C device names Linux gives SPD EEPROMs it
// instantiates from the memory controller's SMBus (i2c_register_spd): "spd"
// (at24, DDR3 and earlier), "ee1004" (DDR4) and "spd5118" (DDR5).
var spdDeviceNames = map[string]bool{"spd": true, "ee1004": true, "spd5118": true}

// readSPDs reads every SPD EEPROM the kernel exposes.
func readSPDs(root sysroot.Root) []report.SPD {
	devices, _ := root.Glob("/sys/bus/i2c/devices/*")
	var out []report.SPD
	for _, dev := range devices {
		name, err := root.ReadFile(dev + "/name")
		if err != nil || !spdDeviceNames[strings.TrimSpace(string(name))] {
			continue
		}
		spd := report.SPD{Device: path.Base(dev)}
		if eeprom, ok := readEEPROM(root, dev); ok {
			decodeSPD(&spd, eeprom)
		}
		out = append(out, spd)
	}
	return out
}

// readEEPROM reads the EEPROM contents: the legacy "eeprom" attribute, or the
// nvmem device the driver registered under the I2C device.
func readEEPROM(root sysroot.Root, dev string) ([]byte, bool) {
	if data, err := root.ReadFile(dev + "/eeprom"); err == nil && len(data) > 0 {
		return data, true
	}
	nvmems, _ := root.Glob(dev + "/*/nvmem")
	for _, n := range nvmems {
		if data, err := root.ReadFile(n); err == nil && len(data) > 0 {
			return data, true
		}
	}
	return nil, false
}

// spdLayout is where one DRAM generation keeps the fields Burner reports
// (JEDEC 21-C Annexes K, L and the JESD400-5 DDR5 SPD).
type spdLayout struct {
	name   string
	size   int      // bytes needed to decode
	crcs   [][2]int // [from, to): CRC over data[from:to], stored LSB-first at data[to:to+2]
	serial int      // 4-byte module serial number
	part   [2]int   // [from, to) ASCII module part number
}

var spdLayouts = map[byte]spdLayout{
	0x0B: {name: "DDR3", size: 256, crcs: [][2]int{{0, 126}}, serial: 122, part: [2]int{128, 146}},
	0x0C: {name: "DDR4", size: 512, crcs: [][2]int{{0, 126}, {128, 254}}, serial: 325, part: [2]int{329, 349}},
	0x12: {name: "DDR5", size: 1024, crcs: [][2]int{{0, 510}}, serial: 517, part: [2]int{521, 551}},
}

// decodeSPD fills in what the EEPROM contents reveal. An unknown DRAM type or
// a short read leaves the fields absent.
func decodeSPD(spd *report.SPD, data []byte) {
	if len(data) < 3 {
		return
	}
	l, ok := spdLayouts[data[2]]
	if !ok || len(data) < l.size {
		return
	}
	if l.name == "DDR3" && data[0]&0x80 != 0 {
		l.crcs = [][2]int{{0, 117}} // CRC covers bytes 0-116 only
	}
	spd.MemoryType = l.name
	valid := true
	for _, c := range l.crcs {
		stored := uint16(data[c[1]]) | uint16(data[c[1]+1])<<8
		if crc16XMODEM(data[c[0]:c[1]]) != stored {
			valid = false
		}
	}
	spd.ChecksumOK = &valid
	serial := data[l.serial : l.serial+4]
	if strings.Trim(string(serial), "\x00") != "" && strings.Trim(string(serial), "\xff") != "" {
		spd.Serial = fmt.Sprintf("%X", serial)
	}
	spd.PartNumber = clean(strings.TrimRight(string(data[l.part[0]:l.part[1]]), " \x00\xff"))
}

// crc16XMODEM is the JEDEC SPD checksum: CRC-16 with polynomial 0x1021 and
// initial value 0.
func crc16XMODEM(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc ^= uint16(b) << 8
		for range 8 {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}
