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
// passed: exit status 0.
func StandInStressNGPass() string {
	return `cat <<'EOF'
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
	return `cat <<'EOF'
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

// StandInEndOfRunAction imitates poweroff, reboot or halt: instead of acting
// on the machine it appends its own name and arguments, one line per call, to
// $BURNER_TESTPOINT_ACTIONS, which Machine.EndOfRunActions reads. Every new
// Machine has it installed as poweroff, reboot and halt.
func StandInEndOfRunAction() string {
	return `echo "$(basename "$0")${*:+ $*}" >> "$BURNER_TESTPOINT_ACTIONS"
exit 0
`
}

// StandInStressNGPassAfter imitates a passing stress-ng run that takes d.
func StandInStressNGPassAfter(d time.Duration) string {
	return fmt.Sprintf("sleep %.3f\n", d.Seconds()) + StandInStressNGPass()
}

// StandInStressNGHang imitates a stress-ng run that never finishes.
func StandInStressNGHang() string {
	return "exec sleep 3600\n"
}
