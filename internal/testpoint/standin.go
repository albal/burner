package testpoint

import (
	"fmt"
	"time"
)

// Stand-in tool behaviours for Machine.InstallTool. Each returns a POSIX shell
// script body that imitates the real tool's output and exit status closely
// enough for the controller to interpret it. Add new behaviours here (hang,
// crash, run slowly, ...) as later tickets need them.

// StandInStressNGPass imitates a stress-ng --verify run where every stressor
// passed: exit status 0. It records its calls.
func StandInStressNGPass() string {
	return recordCall + `cat <<'EOF'
stress-ng: info:  [4242] setting to a 1 min, 0 secs run per stressor
stress-ng: info:  [4242] dispatching hogs: 4 cpu
stress-ng: info:  [4242] skipped: 0
stress-ng: info:  [4242] passed: 4: cpu (4)
stress-ng: info:  [4242] failed: 0
stress-ng: info:  [4242] metrics untrustworthy: 0
stress-ng: info:  [4242] successful run completed in 1 min, 0.01 secs
EOF
exit 0
`
}

// StandInStressNGMismatch imitates a stress-ng --verify run where a stressor
// detected a verification mismatch: a "fail:" line and exit status 2 ("one or
// more stressors failed").
func StandInStressNGMismatch() string {
	return recordCall + `cat <<'EOF'
stress-ng: info:  [4242] setting to a 1 min, 0 secs run per stressor
stress-ng: info:  [4242] dispatching hogs: 4 cpu
stress-ng: fail:  [4245] cpu: sqrt error detected on sqrt(1.000000)
stress-ng: info:  [4242] skipped: 0
stress-ng: info:  [4242] passed: 3: cpu (3)
stress-ng: info:  [4242] failed: 1: cpu (1)
stress-ng: info:  [4242] metrics untrustworthy: 0
stress-ng: info:  [4242] unsuccessful run completed in 1 min, 0.01 secs
EOF
exit 2
`
}

// StandInStressNGError imitates stress-ng failing for a reason other than a
// verification mismatch (bad options, harness error): exit status 1.
func StandInStressNGError() string {
	return `echo "stress-ng: error: [4242] cpu: could not allocate resources" >&2
exit 1
`
}

// StandInStressNGStressorFailed imitates a stress-ng run where a stressor
// failed to run (here, out of memory) without reporting a verification
// failure: "error:" lines but no "fail:" line, and exit status 2.
func StandInStressNGStressorFailed() string {
	return recordCall + `cat <<'EOF'
stress-ng: info:  [4242] setting to a 1 min, 0 secs run per stressor
stress-ng: info:  [4242] dispatching hogs: 4 matrix
stress-ng: error: [4243] matrix: mmap failed, errno=12 (Out of memory)
stress-ng: error: [4242] matrix: [4243] terminated with an error, exit status=2 (stressor failed)
stress-ng: info:  [4242] skipped: 0
stress-ng: info:  [4242] passed: 3: matrix (3)
stress-ng: info:  [4242] failed: 1: matrix (1)
stress-ng: info:  [4242] metrics untrustworthy: 0
stress-ng: info:  [4242] unsuccessful run completed in 1 min, 0.01 secs
EOF
exit 2
`
}

// StandInEndOfRunAction imitates poweroff, reboot or halt: instead of acting
// on the machine it appends its own name and arguments, one line per call, to
// $BURNER_TESTPOINT_ACTIONS, which Machine.EndOfRunActions reads. Every new
// Machine has it installed as poweroff, reboot and halt.
func StandInEndOfRunAction() string {
	return `echo "$(basename "$0")${*:+ $*}" >> "$BURNER_TESTPOINT_ACTIONS"
exit 0
`
}

// recordCall makes a stand-in append its name and arguments, one line per
// call, to $BURNER_TESTPOINT_CALLS, which Machine.ToolCalls reads.
const recordCall = `echo "$(basename "$0")${*:+ $*}" >> "$BURNER_TESTPOINT_CALLS"
`

// StandInStressapptestPass imitates a stressapptest run that found no
// problems: "Status: PASS" and exit status 0. It records its calls. Every new
// Machine has it installed.
func StandInStressapptestPass() string {
	return recordCall + `cat <<'EOF'
Log: Commandline - stressapptest -M 256 -s 20 -W --no_timestamps
Stats: SAT revision 1.0.11_autoconf, 64 bit binary
Stats: Starting SAT, 256M, 20 seconds
Log: Seconds remaining: 10
Stats: Found 0 hardware incidents
Stats: Completed: 49088.00M in 20.01s 2453.27MB/s, with 0 hardware incidents, 0 errors
Stats: Memory Copy: 49088.00M at 2454.39MB/s

Status: PASS - please verify no corrected errors

EOF
exit 0
`
}

// StandInStressapptestMiscompare imitates a stressapptest run that found two
// miscompares: "Hardware Error: miscompare" lines giving the virtual and
// physical address of each, "Status: FAIL - test discovered HW problems" and
// exit status 1. It records its calls.
func StandInStressapptestMiscompare() string {
	return recordCall + `cat <<'EOF'
Log: Commandline - stressapptest -M 256 -s 20 -W --no_timestamps
Stats: SAT revision 1.0.11_autoconf, 64 bit binary
Stats: Starting SAT, 256M, 20 seconds
Report Error: miscompare : DIMM Unknown : 1 : 571s
Hardware Error: miscompare on CPU 5(<-5) at 0x7f3c1a2b4008(0x1234567008:DIMM Unknown): read:0x4e8a6c1d2b3f5a77, reread:0x4e8a6c1d2b3f5a77 expected:0x4e8a6c1d2b3f5a76. 'walkingOnes'.
Report Error: miscompare : DIMM Unknown : 1 : 572s
Hardware Error: miscompare on CPU 2(<-2) at 0x7f3c1a2b5010(0x1234568010:DIMM Unknown): read:0x0000000000000001, reread:0x0000000000000001 expected:0x0000000000000000. 'walkingZeros'.
Stats: Found 2 hardware incidents
Stats: Completed: 49088.00M in 20.01s 2453.27MB/s, with 2 hardware incidents, 0 errors

Status: FAIL - test discovered HW problems

EOF
exit 1
`
}

// StandInStressapptestProceduralError imitates stressapptest failing for a
// reason other than a hardware problem: "Status: FAIL - test encountered
// procedural errors" and exit status 1. It records its calls.
func StandInStressapptestProceduralError() string {
	return recordCall + `cat <<'EOF'
Log: Commandline - stressapptest -M 256 -s 20 -W --no_timestamps
Process Error: Failed to allocate memory
Process Error: Fatal issue encountered. See above logs for details.

Status: FAIL - test encountered procedural errors

EOF
exit 1
`
}

// StandInMemtesterFailure imitates a memtester run where two tests failed:
// test names on stdout, "FAILURE: ... at offset 0x..." lines on stderr, and
// exit status 4 ("a test other than Stuck Address failed"). It records its
// calls.
func StandInMemtesterFailure() string {
	return recordCall + `cat <<'EOF'
memtester version 4.6.0 (64-bit)
Copyright (C) 2001-2020 Charles Cazabon.
Licensed under the GNU General Public License version 2 (only).

pagesize is 4096
pagesizemask is 0xfffffffffffff000
want 2048MB (2147483648 bytes)
got  2048MB (2147483648 bytes), trying mlock ...locked.
Loop 1/1:
  Stuck Address       : ok
EOF
printf '  Random Value        : '
echo 'FAILURE: 0x5555555555555555 != 0x5555555555555554 at offset 0x0a3f1c08.' >&2
echo 'Skipping to next test...' >&2
printf '\n  Compare XOR         : '
echo 'FAILURE: 0x1234567812345678 != 0x1234567812345679 at offset 0x0b000010.' >&2
echo 'Skipping to next test...' >&2
printf '\n\nDone.\n'
exit 4
`
}

// StandInMemtesterCannotStart imitates memtester failing to start (here, too
// little memory to lock): exit status 1. It records its calls.
func StandInMemtesterCannotStart() string {
	return recordCall + `echo 'memtester version 4.6.0 (64-bit)'
echo 'failed to mlock mmap'"'"'ed space' >&2
exit 1
`
}

// StandInMemtesterPass imitates a memtester run where every test passed:
// exit status 0. It records its calls. Every new Machine has it installed.
func StandInMemtesterPass() string {
	return recordCall + `cat <<'EOF'
memtester version 4.6.0 (64-bit)
Copyright (C) 2001-2020 Charles Cazabon.
Licensed under the GNU General Public License version 2 (only).

pagesize is 4096
pagesizemask is 0xfffffffffffff000
want 2048MB (2147483648 bytes)
got  2048MB (2147483648 bytes), trying mlock ...locked.
Loop 1/1:
  Stuck Address       : ok
  Random Value        : ok
  Compare XOR         : ok
  Walking Ones        : ok
  Walking Zeroes      : ok
  8-bit Writes        : ok
  16-bit Writes       : ok

Done.
EOF
exit 0
`
}

// StandInStressNGPassAfter imitates a passing stress-ng run that takes d.
func StandInStressNGPassAfter(d time.Duration) string {
	return fmt.Sprintf("sleep %.3f\n", d.Seconds()) + StandInStressNGPass()
}

// StandInStressNGHang imitates a stress-ng run that never finishes.
func StandInStressNGHang() string {
	return recordCall + "exec sleep 3600\n"
}
