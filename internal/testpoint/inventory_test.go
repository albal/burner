package testpoint

import (
	"os"
	"testing"
)

func TestEveryReportIdentifiesTheMachineBySMBIOSUUIDAndSerial(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL)
	machine.InstallTool("stress-ng", StandInStressNGPass())
	machine.SetSMBIOS(SMBIOS{
		SystemUUID:   "4c4c4544-0042-3510-8052-b4c04f4e3732",
		SystemSerial: "B5RN72",
	})

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}

	reports := collector.OnlyRun(t)
	assertKinds(t, reports, "started", "final")
	for _, r := range reports {
		if r.RunID == "" {
			t.Errorf("%s: no run_id", r.File)
		}
		if got := r.Machine.SystemUUID; got != "4c4c4544-0042-3510-8052-b4c04f4e3732" {
			t.Errorf("%s: machine.system_uuid %q, want the SMBIOS system UUID", r.File, got)
		}
		if got := r.Machine.Serial; got != "B5RN72" {
			t.Errorf("%s: machine.serial %q, want the SMBIOS system serial", r.File, got)
		}
	}
}

func TestMissingOrPlaceholderIdentityIsReportedAbsent(t *testing.T) {
	for name, smbios := range map[string]SMBIOS{
		"not exposed": {},
		// Firmware placeholders: SMBIOS reserves an all-FF UUID for "not
		// present" and vendors leave template text in unset strings.
		"placeholders": {SystemUUID: "ffffffff-ffff-ffff-ffff-ffffffffffff", SystemSerial: "To Be Filled By O.E.M."},
	} {
		t.Run(name, func(t *testing.T) {
			collector := StartCollector(t)
			machine := NewMachine(t)
			machine.SetCmdline("report_url=" + collector.URL)
			machine.InstallTool("stress-ng", StandInStressNGPass())
			machine.SetSMBIOS(smbios)

			if res := machine.RunController(runTimeout); res.ExitCode != 0 {
				t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
			}

			reports := collector.OnlyRun(t)
			assertKinds(t, reports, "started", "final")
			for _, r := range reports {
				machineID, _ := r.Fields["machine"].(map[string]any)
				for _, key := range []string{"system_uuid", "serial"} {
					if v, ok := machineID[key]; ok {
						t.Errorf("%s: machine.%s = %q, want it absent", r.File, key, v)
					}
				}
			}
		})
	}
}

func TestStartedReportCarriesHardwareInventory(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL)
	machine.InstallTool("stress-ng", StandInStressNGPass())
	machine.SetSMBIOS(SMBIOS{
		SystemUUID:   "4c4c4544-0042-3510-8052-b4c04f4e3732",
		SystemSerial: "B5RN72",
		BoardVendor:  "Dell Inc.",
		BoardName:    "0YXT73",
		BoardSerial:  "/B5RN72/CNFCW0022P0123/",
		BIOSVendor:   "Dell Inc.",
		BIOSVersion:  "2.18.0",
		BIOSDate:     "07/14/2023",
		Processors: []SMBIOSProcessor{{
			Socket:       "CPU1",
			Manufacturer: "Intel",
			Version:      "Intel(R) Xeon(R) Gold 6248 CPU @ 2.50GHz",
			ID:           [8]byte{0x57, 0x06, 0x05, 0x00, 0xFF, 0xFB, 0xEB, 0xBF},
		}},
		MemoryDevices: []SMBIOSMemoryDevice{
			{Locator: "A1", BankLocator: "Not Specified", SizeMB: 16384, Manufacturer: "Samsung", Serial: "40D3A1F2", PartNumber: "M393A2K43CB2-CTD"},
			{Locator: "A2", BankLocator: "Not Specified", SizeMB: 0, Manufacturer: "Not Specified", Serial: "Not Specified", PartNumber: "Not Specified"},
			{Locator: "B1", BankLocator: "Not Specified", SizeMB: 65536, Manufacturer: "Micron", Serial: "2C9F11E0", PartNumber: "MTA36ASF8G72PZ-2G9E1"},
		},
	})

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}

	reports := collector.OnlyRun(t)
	assertKinds(t, reports, "started", "final")
	assertJSON(t, reports[0], "inventory.board", map[string]any{
		"vendor": "Dell Inc.", "name": "0YXT73", "serial": "/B5RN72/CNFCW0022P0123/",
	})
	assertJSON(t, reports[0], "inventory.bios", map[string]any{
		"vendor": "Dell Inc.", "version": "2.18.0", "date": "07/14/2023",
	})
	assertJSON(t, reports[0], "inventory.cpus", []any{map[string]any{
		"socket":       "CPU1",
		"manufacturer": "Intel",
		"version":      "Intel(R) Xeon(R) Gold 6248 CPU @ 2.50GHz",
		"id":           "57 06 05 00 FF FB EB BF", // as dmidecode prints it
	}})
	assertJSON(t, reports[0], "inventory.dimms", []any{
		map[string]any{"locator": "A1", "populated": true, "size_mb": 16384.0, "manufacturer": "Samsung", "serial": "40D3A1F2", "part_number": "M393A2K43CB2-CTD"},
		map[string]any{"locator": "A2", "populated": false},
		map[string]any{"locator": "B1", "populated": true, "size_mb": 65536.0, "manufacturer": "Micron", "serial": "2C9F11E0", "part_number": "MTA36ASF8G72PZ-2G9E1"},
	})
}

func TestInventoryWithoutSMBIOSTableIsAbsentNotGuessed(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL)
	machine.InstallTool("stress-ng", StandInStressNGPass())
	machine.SetSMBIOS(SMBIOS{BIOSVersion: "1.0.3"}) // nothing else exposed

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}

	reports := collector.OnlyRun(t)
	assertKinds(t, reports, "started", "final")
	assertJSON(t, reports[0], "inventory", map[string]any{
		"bios": map[string]any{"version": "1.0.3"},
	})
}

func TestCorruptSPDIsFlaggedWithoutChangingTheVerdict(t *testing.T) {
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL)
	machine.InstallTool("stress-ng", StandInStressNGPass())
	machine.AddSPD("0-0050", "ee1004", SPDDDR4([4]byte{0x40, 0xD3, 0xA1, 0xF2}, "M393A2K43CB2-CTD"))
	corrupt := SPDDDR4([4]byte{0x2C, 0x9F, 0x11, 0xE0}, "MTA36ASF8G72PZ-2G9E1")
	corrupt[18] ^= 0x01 // a bit flip in the base configuration block
	machine.AddSPD("0-0051", "ee1004", corrupt)

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}

	reports := collector.OnlyRun(t)
	assertKinds(t, reports, "started", "final")
	assertJSON(t, reports[0], "inventory.spd", []any{
		map[string]any{"device": "0-0050", "memory_type": "DDR4", "serial": "40D3A1F2", "part_number": "M393A2K43CB2-CTD", "checksum_ok": true},
		map[string]any{"device": "0-0051", "memory_type": "DDR4", "serial": "2C9F11E0", "part_number": "MTA36ASF8G72PZ-2G9E1", "checksum_ok": false},
	})
	if got := reports[1].Verdict; got != "PASS" {
		t.Errorf("final Verdict %q, want PASS: a corrupt SPD alone does not change the Verdict", got)
	}
}

func TestUnreadableSPDIsReportedAbsent(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read a mode-0 file, so the EEPROM cannot be made unreadable")
	}
	collector := StartCollector(t)
	machine := NewMachine(t)
	machine.SetCmdline("report_url=" + collector.URL)
	machine.InstallTool("stress-ng", StandInStressNGPass())
	machine.AddSPD("0-0050", "ee1004", nil) // driver bound but the EEPROM did not read

	if res := machine.RunController(runTimeout); res.ExitCode != 0 {
		t.Fatalf("controller exit code %d, want 0; output:\n%s", res.ExitCode, res.Output)
	}

	reports := collector.OnlyRun(t)
	assertJSON(t, reports[0], "inventory.spd", []any{
		map[string]any{"device": "0-0050"},
	})
}

func TestSPDFixtureCRCMatchesTheJEDECCheckValue(t *testing.T) {
	// JEDEC SPD uses CRC-16/XMODEM, whose standard check value is 0x31C3.
	if got := spdCRC([]byte("123456789")); got != 0x31C3 {
		t.Fatalf("spdCRC(\"123456789\") = %#04x, want 0x31c3", got)
	}
}
