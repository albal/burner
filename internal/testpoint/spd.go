package testpoint

import "os"

// AddSPD puts an SPD EEPROM on the fake machine's SMBus, the way Linux
// exposes one: /sys/bus/i2c/devices/<device>/name holds the driver's device
// name ("ee1004" for DDR4, "spd" for DDR3 and earlier, "spd5118" for DDR5)
// and .../eeprom holds the EEPROM contents. A nil eeprom leaves the file in
// place but unreadable, as when the EEPROM does not answer.
func (m *Machine) AddSPD(device, name string, eeprom []byte) {
	m.t.Helper()
	dir := "/sys/bus/i2c/devices/" + device
	m.WriteFile(dir+"/name", name+"\n")
	m.WriteFile(dir+"/eeprom", string(eeprom))
	if eeprom == nil {
		if err := os.Chmod(m.Root+dir+"/eeprom", 0); err != nil {
			m.t.Fatal(err)
		}
	}
}

// SPDDDR4 returns a valid 512-byte DDR4 SPD (JEDEC 21-C Annex L) with the
// given module serial number and part number, and correct CRCs.
func SPDDDR4(serial [4]byte, part string) []byte {
	spd := make([]byte, 512)
	spd[0] = 0x23 // 384 bytes used, 512 total
	spd[1] = 0x11 // SPD revision 1.1
	spd[2] = 0x0C // DRAM device type: DDR4 SDRAM
	spd[3] = 0x01 // module type: RDIMM
	spd[4] = 0x85 // 8 Gb per die, 4 bank groups
	spd[5] = 0x29
	spd[18] = 0x06 // tCKAVGmin
	for i := 128; i < 254; i++ {
		spd[i] = byte(i) // module-specific bytes, contents unimportant
	}
	spd[320], spd[321] = 0x80, 0xCE // module manufacturer: Samsung
	copy(spd[325:329], serial[:])
	for i := range 20 {
		spd[329+i] = ' '
	}
	copy(spd[329:349], part)
	setCRC := func(from, to int) {
		crc := spdCRC(spd[from:to])
		spd[to], spd[to+1] = byte(crc), byte(crc>>8)
	}
	setCRC(0, 126)   // base configuration, stored at bytes 126-127
	setCRC(128, 254) // module-specific section, stored at bytes 254-255
	return spd
}

// spdCRC is the JEDEC SPD checksum: CRC-16/XMODEM (polynomial 0x1021,
// initial value 0).
func spdCRC(data []byte) uint16 {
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
