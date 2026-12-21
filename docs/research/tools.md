# Test tools: stress-ng, stressapptest, memtester (issues #2, #6, #7, #9)

Sources (read from upstream source, master as of Dec 2026): stress-ng `stress-ng.c`, `stress-ng.h`,
`core-log.c`, `stress-*.c` (github.com/ColinIanKing/stress-ng); stressapptest `src/main.cc`, `sat.cc`,
`worker.cc`, `os.cc`, `logger.cc` (github.com/stressapptest/stressapptest); memtester `memtester.c`, `tests.c`.
Debian versions: **bookworm** stress-ng 0.15.06, stressapptest 1.0.6, memtester 4.6.0;
**trixie** stress-ng 0.19.02, stressapptest 1.0.11, memtester 4.7.1. Pin and re-check strings against the
pinned version (stress-ng output changes between releases).

---------------------------------------------------------------------------------------------------
## 1. stress-ng

### Invocation
`stress-ng --cpu 0 --cpu-method all --verify --timeout 60s --metrics-brief --yaml /tmp/sng.yaml`
- `--<stressor> N` instances (0 = one per online CPU). `--timeout T` (`60`, `60s`, `10m`, `1h`).
- `--verify` (long form only; `-v` means `--verbose`). `--verifiable` lists which stressors support
  verification (present in master; check the pinned version).
- `--metrics` / `-M`, `--metrics-brief`; `--yaml FILE` / `-Y FILE`; `--log-file FILE`; `--log-brief`
  (drops `stress-ng: info:  [pid] ` prefix); `--abort` (stop all stressors if any fails); `--timestamp`;
  `--stderr` (log to stderr; default **stdout**); `--taskset 0-3`; `--times`; `--tz` (thermal zones);
  `--oom-avoid`; `--seed N` / `--no-rand-seed`; `--sequential N`; `--class cpu` with `--all N`.
- `--<stressor>-ops N` bounded ops instead of time.

### Verification support (stressor info `.verify`)
`VERIFY_ALWAYS` (always checks), `VERIFY_OPTIONAL` (checks only with `--verify`), `VERIFY_NONE` (never).
Checked in master source:
| Workload class | Stressor | verify |
|---|---|---|
| integer/ALU | `cpu` (methods incl. int/float/bitops/crc/fft/matrix..., `--cpu-method all`) | OPTIONAL |
| | `intmath`, `bitops` | ALWAYS |
| FP / SIMD | `fp`, `fma`, `vecfp`, `vecwide`, `matrix`, `matrix-3d` | OPTIONAL |
| | `vecmath`, `vecshuf`, `vnni` (AVX-512 VNNI / AVX-VNNI paths) | ALWAYS |
| cache | `l1cache` | OPTIONAL; `cacheline` ALWAYS; `cache` **NONE** |
| memory/controller | `vm` (`--vm-method all`), `stream` | OPTIONAL; `memthrash`, `mcontend` **NONE** |
| crypto/hash | `hash` OPTIONAL; `crypt` ALWAYS; `ipsec-mb` NONE |
So "with result verification" ⇒ prefer cpu/intmath/bitops (ALU), fp/fma/vecmath/vecwide/vecfp/matrix/vnni
(FP/SIMD — stress-ng uses compiler target_clones to emit SSE/AVX/AVX2/AVX-512 variants where the CPU has
them), cacheline/l1cache (cache coherency), vm/stream (memory controller). `cache`, `memthrash`, `mcontend`
add load but cannot detect corruption.

### Log line format (core-log.c `pr_msg`)
`"%s: %s%s [%d] "` = prog, optional timestamp, type, pid. Types: `"info: "`, `"fail: "`, `"warn: "`,
`"error:"`, `"debug:"`, `"metrc:"` ⇒ **two spaces before `[` for info/fail/warn, one for error/debug**:
```
stress-ng: info:  [4213] setting to a 1 min run per stressor
stress-ng: info:  [4213] dispatching hogs: 4 cpu
stress-ng: fail:  [4215] cpu: cpu loop 0..16383 sum was 134209535 and did not match the expected value of 134209536
stress-ng: error: [4213] cpu: [4215] terminated with an error, exit status=2 (stressor failed)
stress-ng: info:  [4213] skipped: 0
stress-ng: info:  [4213] passed: 3: cpu (3)
stress-ng: info:  [4213] failed: 1: cpu (1)
stress-ng: info:  [4213] metrics untrustworthy: 0
stress-ng: info:  [4213] unsuccessful run completed in 1 min, 0.12 secs
```
Pass case ends with `passed: 4: cpu (4)`, `failed: 0`, `successful run completed in ...`.
Summary format: `<name>: <n>: <stressor> (<count>) [<stressor> (<count>)...]` or `<name>: 0`.
Verification failures are always `pr_fail` ⇒ lines containing ` fail:  [`; their text is stressor-specific
(e.g. `fp: ... verification failure on element 3, got ..., expected ...`,
`vecmath: 16 x 8 bit vector checksum mismatch, got 0x.., expected 0x..`, `vnni: checksum mismatch for ...`,
`vm: detected 3 memory errors`, `vm: detected N bit errors while ...`). Caveat: some `fail:` lines are
resource problems (`vm: calloc failed on vm_swap`), so the controller can't tell a mismatch from a
setup failure by the `fail:` prefix alone — treat exit 2 + `fail:` as mismatch (the conservative reading the spec wants).
After 5 `fail` lines stress-ng emits `... info: 5 failures reached, aborting stress process` and stops.
Optional timestamp form (`--timestamp`): `stress-ng: 12:34:56.78 fail:  [4215] ...`.

### Exit codes (stress-ng.h)
| Code | Name | Meaning |
|---|---|---|
| 0 | EXIT_SUCCESS | all passed |
| 1 | EXIT_FAILURE | stress-ng core failure (bad args, setup failure) |
| **2** | EXIT_NOT_SUCCESS | **one or more stressors failed (incl. verification failure)** |
| 3 | EXIT_NO_RESOURCE | stressor couldn't get resources (skipped) |
| 4 | EXIT_NOT_IMPLEMENTED | stressor not implemented on this system |
| 5 | EXIT_SIGNALED | stressor killed by signal |
| 6 | EXIT_BY_SYS_EXIT | stressor called exit() unexpectedly |
| 7 | EXIT_METRICS_UNTRUSTWORTHY | bogo-op counter/metrics corrupted (also suspicious of HW!) |
Final exit precedence: `!success` → 2, else `!resource_success` → 3, else `!metrics_success` → 7, else ret.
Recommended Burner mapping: exit 2 or any ` fail:  [` line ⇒ verification mismatch ⇒ `FAIL`;
exit 7 ⇒ treat as FAIL or warning (Profile decision); 1/3/4 ⇒ tool error (not a hardware mismatch;
Verdict likely ABORT); signal death of stress-ng itself ⇒ ABORT.

### YAML (`--yaml FILE`)
```
---
system-info:
      stress-ng-version: 0.19.02
      run-by: root
      ...
metrics:
    - stressor: cpu
      bogo-ops: 123456
      bogo-ops-per-second-usr-sys-time: 1234.5
      bogo-ops-per-second-real-time: 1230.1
      wall-clock-time: 60.01
      user-time: 239.8
      system-time: 0.1
      cpu-usage-per-instance: 99.9
      max-rss: 4096
...
```
Pass/fail is NOT reliably in YAML across versions — use exit code + `fail:` lines.

---------------------------------------------------------------------------------------------------
## 2. stressapptest

### Flags (sat.cc `PrintHelp`)
`-M mbytes` RAM to test (default: most of free RAM); `-s seconds` duration; `-W` more CPU-stressful
memory copy (SSE/AVX copy, also exercises CPU); `-m N` copy threads (default ≈ #CPUs); `-i N` invert threads;
`-C N` CPU-stress threads; `-l logfile`; `-v level` verbosity (default 8); `--printsec secs`;
`--no_timestamps`; `--max_errors n`; `--stop_on_errors`; `--force_errors` (inject fake miscompares — useful
to test the parser end-to-end); `-H mbytes` min hugepages; `--reserve-memory`; `-A` degraded mode;
`--no_errors` (skip ECC/error poll). Typical: `stressapptest -M 12000 -s 600 -W --no_timestamps`.

### Output
Timestamp prefix unless `--no_timestamps`: `2026/12/20-18:45:01(UTC) ` (`%Y/%m/%d-%H:%M:%S(%Z) `).
Normal run (with `--no_timestamps`):
```
Log: Commandline - stressapptest -M 256 -s 20 -W --no_timestamps
Stats: SAT revision 1.0.11_autoconf, 64 bit binary
Log: reproducible  ...
Stats: Starting SAT, 256M, 20 seconds
Log: Seconds remaining: 10
Stats: Found 0 hardware incidents
Stats: Completed: 49088.00M in 20.01s 2453.27MB/s, with 0 hardware incidents, 0 errors
Stats: Memory Copy: 49088.00M at 2454.39MB/s
...

Status: PASS - please verify no corrected errors

```
Failure lines (worker.cc `ProcessError`, os.cc `ErrorReport`):
```
Report Error: miscompare : DIMM Unknown : 1 : 571s
Hardware Error: miscompare on CPU 5(<-5) at 0x7f3c1a2b4008(0x1234567008:DIMM Unknown): read:0x4e8a6c1d2b3f5a77, reread:0x4e8a6c1d2b3f5a77 expected:0x4e8a6c1d2b3f5a76. 'walkingOnes'.
Stats: Found 1 hardware incidents
Stats: Completed: 49088.00M in 20.01s 2453.27MB/s, with 1 hardware incidents, 0 errors

Status: FAIL - test discovered HW problems

```
- Exact format: `"%s: miscompare on CPU %d(<-%d) at %p(0x%llx:%s): read:0x%016llx, reread:0x%016llx expected:0x%016llx. '%s'%s.\n"`
  — prefix `%s` is `Hardware Error`, `Page Error` or `Block Error`; `%p` = virtual address; `0x%llx` =
  **physical address** (from /proc/self/pagemap; `0x0` if unavailable/not root); `%s` = DIMM string
  (`DIMM Unknown` on stock Linux); final `%s` is ` read error` when reread==expected (transient read).
- `Report Error: <symptom> : <part> : <count> : <secs>s` — parseable summary line.
- Tag errors: `... Tag from %p(0x%llx:%s) (read error|write error) miscompare on CPU ...`.
- Only the first ~30 errors are printed at priority 0; later ones are suppressed.
- Other statuses: `Status: FAIL - test encountered procedural errors` (setup/runtime problem, e.g.
  `Process Error: ...`); this is NOT a hardware miscompare.
- First failing address: take the first `miscompare ... at <vaddr>(0x<paddr>:...)` line; prefer paddr when non-zero.

### Exit codes (main.cc)
`0` = PASS; **`1`** = any HW error (`errors() != 0`) **or** procedural failure (`status() != 0`, logs
`Process Error: Fatal issue encountered. See above logs for details.`); `255` = could not allocate Sat object.
⇒ Exit code alone cannot distinguish HW failure from tool failure: parse the `Status:` line
(`discovered HW problems` ⇒ FAIL Verdict; `procedural errors` ⇒ tool error/ABORT).

---------------------------------------------------------------------------------------------------
## 3. memtester

### Invocation
`memtester <mem>[B|K|M|G] [loops]` (default unit MB; loops omitted/0 = forever). Options
`-p physaddrbase [-d device] [-u]` test a physical range through `/dev/mem` — **blocked under lockdown**.
Env `MEMTESTER_TEST_MASK` selects tests. Usage on error:
`Usage: memtester [-p physaddrbase [-d device] [-u]] <mem>[B|K|M|G] [loops]`.
Example: `memtester 2048M 1`.

### Output (stdout; FAILURE lines on **stderr**)
```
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
  Compare SUB         : ok
  Compare MUL         : ok
  Compare DIV         : ok
  Compare OR          : ok
  Compare AND         : ok
  Sequential Increment: ok
  Solid Bits          : ok
  Block Sequential    : ok
  Checkerboard        : ok
  Bit Spread          : ok
  Bit Flip            : ok
  Walking Ones        : ok
  Walking Zeroes      : ok
  8-bit Writes        : ok
  16-bit Writes       : ok

Done.
```
(Test name printed with `"  %-20s: "`. Real output also contains progress spinners/`setting  N`/`testing  N`
overwritten with `\b` backspaces — strip `\b` runs before parsing.)
Failure lines (tests.c):
```
FAILURE: 0x5555555555555555 != 0x5555555555555554 at offset 0x0a3f1c08.
FAILURE: possible bad address line at offset 0x0a3f1c08.
Skipping to next test...
```
With `-p`: `... at physical address 0x%08lx.` Note: **offset is relative to memtester's buffer (virtual),
not a physical address**; report it as `offset` not `address` unless `-p` was used.
Other: `failed to mlock mmap'ed space`, `Continuing with unlocked memory; testing will be slower and less reliable.`,
`over system/pre-process limit, reducing...`, `insufficient permission.`

### Exit codes (bitmask, memtester.c)
| Bit | Value | Meaning |
|---|---|---|
| — | 0 | all tests ok |
| EXIT_FAIL_NONSTARTER | 0x01 | could not start (bad args, alloc/mmap failure, usage) |
| EXIT_FAIL_ADDRESSLINES | 0x02 | Stuck Address test failed |
| EXIT_FAIL_OTHERTEST | 0x04 | any other test failed |
So 2, 4, 6 ⇒ RAM mismatch ⇒ FAIL; 1 ⇒ tool error.

---------------------------------------------------------------------------------------------------
## 4. Stand-in script sketches (macOS /bin/sh, for test point 1)
Select behaviour via env var or a sidecar file in the fake root, e.g. `BURNER_FAKE_MODE=pass|fail|hang|error`.
```sh
#!/bin/sh
# fake stress-ng
pid=$$
echo "stress-ng: info:  [$pid] dispatching hogs: 4 cpu"
case "$BURNER_FAKE_MODE" in
  fail) echo "stress-ng: fail:  [$((pid+1))] cpu: cpu loop 0..16383 sum was 134209535 and did not match the expected value of 134209536"
        echo "stress-ng: error: [$pid] cpu: [$((pid+1))] terminated with an error, exit status=2 (stressor failed)"
        echo "stress-ng: info:  [$pid] passed: 3: cpu (3)"; echo "stress-ng: info:  [$pid] failed: 1: cpu (1)"
        echo "stress-ng: info:  [$pid] unsuccessful run completed in 1.00 secs"; exit 2 ;;
  hang) exec sleep 100000 ;;
  *)    echo "stress-ng: info:  [$pid] passed: 4: cpu (4)"; echo "stress-ng: info:  [$pid] failed: 0"
        echo "stress-ng: info:  [$pid] successful run completed in 1.00 secs"; exit 0 ;;
esac
```
stressapptest fail: print the `Hardware Error: miscompare ...` line, `Status: FAIL - test discovered HW problems`, exit 1.
memtester fail: print `  Random Value        : ` to stdout, `FAILURE: ... at offset 0x...` to stderr, `Done.`, exit 4.
