package testpoint

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
)

// SMBIOS is fixture SMBIOS/DMI data for a fake machine, laid out the way Linux
// exposes it: string attributes under /sys/class/dmi/id and the raw SMBIOS
// structure table at /sys/firmware/dmi/tables/DMI. Empty fields are left out
// entirely, as on firmware that does not provide them; the table is written
// only if it has Processors or MemoryDevices.
type SMBIOS struct {
	// /sys/class/dmi/id
	SystemUUID   string // product_uuid
	SystemSerial string // product_serial
	BoardVendor  string // board_vendor
	BoardName    string // board_name
	BoardSerial  string // board_serial
	BIOSVendor   string // bios_vendor
	BIOSVersion  string // bios_version
	BIOSDate     string // bios_date
	ChassisType  int    // chassis_type (DSP0134 code, e.g. 3 desktop, 10 notebook); 0 leaves it out

	// /sys/firmware/dmi/tables/DMI
	Processors    []SMBIOSProcessor    // type 4 structures
	MemoryDevices []SMBIOSMemoryDevice // type 17 structures
}

// SMBIOSProcessor is an SMBIOS Processor Information (type 4) structure.
type SMBIOSProcessor struct {
	Socket       string
	Manufacturer string
	Version      string
	ID           [8]byte // Processor ID: CPUID leaf 1 EAX then EDX, little-endian
}

// SMBIOSMemoryDevice is an SMBIOS Memory Device (type 17) structure: one DIMM
// slot. SizeMB 0 is an empty slot.
type SMBIOSMemoryDevice struct {
	Locator, BankLocator             string
	SizeMB                           int
	Manufacturer, Serial, PartNumber string
}

// SetSMBIOS writes fixture SMBIOS data to the fake machine.
func (m *Machine) SetSMBIOS(s SMBIOS) {
	m.t.Helper()
	for name, value := range map[string]string{
		"product_uuid":   s.SystemUUID,
		"product_serial": s.SystemSerial,
		"board_vendor":   s.BoardVendor,
		"board_name":     s.BoardName,
		"board_serial":   s.BoardSerial,
		"bios_vendor":    s.BIOSVendor,
		"bios_version":   s.BIOSVersion,
		"bios_date":      s.BIOSDate,
	} {
		if value != "" {
			m.WriteFile("/sys/class/dmi/id/"+name, strings.TrimRight(value, "\n")+"\n")
		}
	}
	if s.ChassisType != 0 {
		m.WriteFile("/sys/class/dmi/id/chassis_type", fmt.Sprintf("%d\n", s.ChassisType))
	}
	if len(s.Processors)+len(s.MemoryDevices) > 0 {
		m.WriteFile("/sys/firmware/dmi/tables/DMI", string(s.table()))
	}
}

// table encodes the SMBIOS structure table (SMBIOS 3.x layout), ending with
// the End-of-Table (type 127) structure.
func (s SMBIOS) table() []byte {
	var t bytes.Buffer
	handle := uint16(0x0400)
	add := func(typ byte, formatted []byte, strs ...string) {
		// Header: type, length (of the formatted area), handle.
		t.WriteByte(typ)
		t.WriteByte(byte(4 + len(formatted)))
		binary.Write(&t, binary.LittleEndian, handle)
		handle++
		t.Write(formatted)
		for _, s := range strs {
			t.WriteString(s)
			t.WriteByte(0)
		}
		if len(strs) == 0 {
			t.WriteByte(0)
		}
		t.WriteByte(0)
	}
	// strings numbers non-empty strings from 1 in order; 0 means "no string".
	type strtab struct{ list []string }
	ref := func(st *strtab, s string) byte {
		if s == "" {
			return 0
		}
		st.list = append(st.list, s)
		return byte(len(st.list))
	}

	for _, p := range s.Processors {
		var st strtab
		f := make([]byte, 0x2A-4) // SMBIOS 2.5+ length 0x2A
		f[0x04-4] = ref(&st, p.Socket)
		f[0x05-4] = 0x03 // central processor
		f[0x06-4] = 0x01 // family: other
		f[0x07-4] = ref(&st, p.Manufacturer)
		copy(f[0x08-4:], p.ID[:])
		f[0x10-4] = ref(&st, p.Version)
		f[0x18-4] = 0x41 // socket populated, CPU enabled
		add(4, f, st.list...)
	}
	for _, d := range s.MemoryDevices {
		var st strtab
		f := make([]byte, 0x28-4)                     // SMBIOS 2.8+ length 0x28
		binary.LittleEndian.PutUint16(f[0x08-4:], 72) // total width
		binary.LittleEndian.PutUint16(f[0x0A-4:], 64) // data width
		switch {
		case d.SizeMB >= 0x7FFF: // too big for the Size word: Extended Size
			binary.LittleEndian.PutUint16(f[0x0C-4:], 0x7FFF)
			binary.LittleEndian.PutUint32(f[0x1C-4:], uint32(d.SizeMB))
		default:
			binary.LittleEndian.PutUint16(f[0x0C-4:], uint16(d.SizeMB))
		}
		f[0x0E-4] = 0x09 // form factor: DIMM
		f[0x10-4] = ref(&st, d.Locator)
		f[0x11-4] = ref(&st, d.BankLocator)
		f[0x12-4] = 0x1A // DDR4
		f[0x17-4] = ref(&st, d.Manufacturer)
		f[0x18-4] = ref(&st, d.Serial)
		f[0x1A-4] = ref(&st, d.PartNumber)
		add(17, f, st.list...)
	}
	add(127, nil)
	return t.Bytes()
}
