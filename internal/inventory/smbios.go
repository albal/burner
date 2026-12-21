package inventory

import (
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/albal/burner/internal/report"
)

// dmiTable is the raw SMBIOS structure table as the kernel exposes it.
const dmiTable = "/sys/firmware/dmi/tables/DMI"

// structure is one SMBIOS structure: its formatted area (including the 4-byte
// header) and its string set.
type structure struct {
	typ       byte
	formatted []byte
	strs      []string
}

// parseSMBIOS splits an SMBIOS structure table into structures, stopping at
// End-of-Table (type 127) or at the first malformed structure.
func parseSMBIOS(table []byte) []structure {
	var out []structure
	for len(table) >= 4 {
		typ, length := table[0], int(table[1])
		if length < 4 || length > len(table) {
			break
		}
		s := structure{typ: typ, formatted: table[:length]}
		// The string set follows, each string NUL-terminated, the set ending
		// with an extra NUL (two NULs if there are no strings).
		rest := table[length:]
		end := -1
		for i := 0; i+1 < len(rest); i++ {
			if rest[i] == 0 && rest[i+1] == 0 {
				end = i
				break
			}
		}
		if end < 0 {
			break
		}
		if end > 0 {
			s.strs = strings.Split(string(rest[:end]), "\x00")
		}
		if typ == 127 {
			break
		}
		out = append(out, s)
		table = rest[end+2:]
	}
	return out
}

// byteAt returns the byte at offset, or false if the structure is too short
// to have that field (older SMBIOS versions).
func (s structure) byteAt(off int) (byte, bool) {
	if off >= len(s.formatted) {
		return 0, false
	}
	return s.formatted[off], true
}

func (s structure) word(off int) (uint16, bool) {
	if off+2 > len(s.formatted) {
		return 0, false
	}
	return binary.LittleEndian.Uint16(s.formatted[off:]), true
}

func (s structure) dword(off int) (uint32, bool) {
	if off+4 > len(s.formatted) {
		return 0, false
	}
	return binary.LittleEndian.Uint32(s.formatted[off:]), true
}

// str returns the string the byte at off refers to, cleaned of placeholders.
func (s structure) str(off int) string {
	n, ok := s.byteAt(off)
	if !ok || n == 0 || int(n) > len(s.strs) {
		return ""
	}
	return clean(s.strs[n-1])
}

// processor decodes a Processor Information (type 4) structure.
func (s structure) processor() report.CPU {
	cpu := report.CPU{
		Socket:       s.str(0x04),
		Manufacturer: s.str(0x07),
		Version:      s.str(0x10),
	}
	if len(s.formatted) >= 0x10 {
		id := s.formatted[0x08:0x10]
		if strings.Trim(string(id), "\x00") != "" { // all zeros: not provided
			cpu.ID = strings.ToUpper(fmt.Sprintf("% x", id))
		}
	}
	return cpu
}

// memoryDevice decodes a Memory Device (type 17) structure.
func (s structure) memoryDevice() report.DIMM {
	d := report.DIMM{
		Locator:     s.str(0x10),
		BankLocator: s.str(0x11),
	}
	size, ok := s.word(0x0C)
	switch {
	case !ok || size == 0xFFFF: // size unknown
		return d
	case size == 0: // no module installed
		d.Populated = new(bool)
		return d
	case size == 0x7FFF: // see Extended Size
		ext, ok := s.dword(0x1C)
		if !ok || ext&0x7FFFFFFF == 0 {
			return d
		}
		d.SizeMB = int(ext & 0x7FFFFFFF)
	case size&0x8000 != 0: // granularity is KB
		d.SizeMB = int(size&0x7FFF) / 1024
	default:
		d.SizeMB = int(size)
	}
	populated := true
	d.Populated = &populated
	d.Manufacturer = s.str(0x17)
	d.Serial = s.str(0x18)
	d.PartNumber = s.str(0x1A)
	return d
}
