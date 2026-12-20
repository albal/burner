// Package inventory reads a machine's hardware inventory and identity from
// the system files Linux exposes: SMBIOS/DMI under /sys/class/dmi/id and
// /sys/firmware/dmi/tables/DMI, and SPD EEPROMs on the I2C/SMBus.
//
// Anything missing, unreadable or a firmware placeholder is reported as
// absent (an empty string, nil or omitted entry), never guessed.
package inventory

import (
	"strings"

	"github.com/albal/burner/internal/report"
	"github.com/albal/burner/internal/sysroot"
)

const dmiID = "/sys/class/dmi/id/"

// Read reads the machine's hardware inventory.
func Read(root sysroot.Root) report.Inventory {
	var inv report.Inventory
	if b := (report.Board{
		Vendor: dmiField(root, "board_vendor"),
		Name:   dmiField(root, "board_name"),
		Serial: dmiField(root, "board_serial"),
	}); b != (report.Board{}) {
		inv.Board = &b
	}
	if b := (report.BIOS{
		Vendor:  dmiField(root, "bios_vendor"),
		Version: dmiField(root, "bios_version"),
		Date:    dmiField(root, "bios_date"),
	}); b != (report.BIOS{}) {
		inv.BIOS = &b
	}
	if table, err := root.ReadFile(dmiTable); err == nil {
		for _, s := range parseSMBIOS(table) {
			switch s.typ {
			case 4:
				inv.CPUs = append(inv.CPUs, s.processor())
			case 17:
				inv.DIMMs = append(inv.DIMMs, s.memoryDevice())
			}
		}
	}
	inv.SPD = readSPDs(root)
	return inv
}

// ReadMachineID reads the SMBIOS system UUID and serial.
func ReadMachineID(root sysroot.Root) report.MachineID {
	return report.MachineID{
		SystemUUID: systemUUID(dmiField(root, "product_uuid")),
		Serial:     dmiField(root, "product_serial"),
	}
}

// dmiField reads one /sys/class/dmi/id attribute, or "" if it is absent.
func dmiField(root sysroot.Root, name string) string {
	data, err := root.ReadFile(dmiID + name)
	if err != nil {
		return ""
	}
	return clean(string(data))
}

// placeholders are strings firmware leaves in SMBIOS fields it does not fill
// in. They identify nothing, so they are treated as absent.
var placeholders = map[string]bool{
	"":                       true,
	"default string":         true,
	"none":                   true,
	"not applicable":         true,
	"not available":          true,
	"not provided":           true,
	"not specified":          true,
	"system serial number":   true,
	"to be filled by o.e.m.": true,
	"unknown":                true,
}

// clean trims an SMBIOS string and maps placeholders to "".
func clean(s string) string {
	s = strings.TrimSpace(s)
	if placeholders[strings.ToLower(s)] {
		return ""
	}
	return s
}

// systemUUID returns the UUID, or "" for the values SMBIOS reserves to mean
// "not present" (all zeros) and "not set" (all ones).
func systemUUID(s string) string {
	digits := strings.ToLower(strings.ReplaceAll(s, "-", ""))
	if strings.Trim(digits, "0") == "" || strings.Trim(digits, "f") == "" {
		return ""
	}
	return s
}
