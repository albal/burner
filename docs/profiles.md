# Profiles

A **Profile** is a named, versioned TOML file that defines what a Run does.
The operator selects one at boot with `profile=` on the kernel command line.

## Selecting a Profile

| `profile=` value                         | Profile used                                              |
| ---------------------------------------- | --------------------------------------------------------- |
| absent or empty                          | the built-in `standard`                                   |
| a name, e.g. `quick`                     | the built-in Profile of that name                         |
| an `http://` or `https://` URL           | the TOML file fetched from that URL (the PXE server)      |

A PXE server supplies its own Profile by serving the TOML file over HTTP and
putting its URL in `profile=`, e.g.
`profile=http://pxe.example/burner/profiles/lane7.toml`. The URL needs no
name match: the Profile's `name` and `version` come from the file.

If the Profile is unknown, cannot be fetched, is not valid TOML, has a setting
Burner does not know (a misspelt key is an error, never ignored) or has an
invalid value, the Run still sends `started` and `final` Reports under the
default settings below. The `final` Report has the Verdict `ABORT` and an
`abort_reason` saying what was wrong, and `profile.name` is the requested
`profile=` value with an empty `version`.

Every Report records the Profile in `profile.name` and `profile.version`.

## Built-in Profiles

Built-in Profiles live in [`internal/profile/builtin/`](../internal/profile/builtin/)
and are embedded in the controller binary.

| Profile    | Approx. duration | Purpose               |
| ---------- | ---------------- | --------------------- |
| `quick`    | ~10 min          | Fast CPU + RAM screen |
| `standard` | ~1 h             | Default lane check    |
| `burn-in`  | 8 h+             | Extended stability    |
| `inject`   | ~1 min           | Test-only; produces an Injected Run (see below) |

Change a built-in's `version` whenever its behaviour changes, so Reports from
different versions can be told apart.

## Format

```toml
name = "lane7"          # required
version = "2024.3"      # required; any string
end_of_run = "poweroff" # poweroff (default), reboot or halt
inject = false          # test-only; true makes an Injected Run (default false)

[heartbeat]
interval = "30s"        # default 30s
missed = 3              # Heartbeats the Collector may miss before ABORT; default 3

[cpu]
duration = "10m"        # required; how long the CPU stage runs (at least 1s)
workloads = ["integer", "cache", "fp-simd", "mixed"] # default: all four, in this order

[thermal]
critical_celsius = 95   # default 95; any hwmon sensor at or above it stops the Run as ABORT
poll_interval = "1s"    # default 1s; how often temperatures and throttle flags are checked

[ram]                   # optional; without it the Run does not verify RAM
free_percent = 90       # share of free RAM each tool tests, 1-95; default 90
stressapptest = "10m"   # run stressapptest for this long; omit to skip
memtester_loops = 1     # run memtester for this many loops; omit to skip

[ecc]
corrected_threshold = 0 # corrected ECC errors a Run tolerates; default 0
```

Durations are Go duration strings: `90s`, `10m`, `1h30m`, `8h`.

| Setting              | Meaning                                                                                       |
| -------------------- | --------------------------------------------------------------------------------------------- |
| `name`, `version`    | Identify the Profile in every Report.                                                         |
| `end_of_run`         | What the machine does after its `final` Report is delivered (see below).                      |
| `heartbeat.interval` | How often the Run sends a Heartbeat.                                                          |
| `heartbeat.missed`   | How many Heartbeats the Collector may miss before it gives the Run an `ABORT` Verdict. Both Heartbeat settings are sent to the Collector in the `started` Report. |
| `cpu.duration`       | How long the CPU verification stage runs, shared equally between its workloads.               |
| `cpu.workloads`      | Which CPU workloads run, one after another, in the order given (see CPU workloads). Must not be empty. |
| `thermal.critical_celsius` | Critical temperature in °C (see Thermal rules).                                         |
| `thermal.poll_interval`    | How often temperatures and throttle flags are checked while tests run.                  |
| `ram.free_percent`   | How much of the machine's free RAM (`MemAvailable` when the stage starts) each RAM tool tests. The rest is left to the kernel and the controller. |
| `ram.stressapptest`  | How long `stressapptest` runs. At least one of `ram.stressapptest` and `ram.memtester_loops` must be set. |
| `ram.memtester_loops`| How many loops `memtester` runs. One loop takes longer the more RAM is tested.                 |
| `ecc.corrected_threshold` | How many corrected ECC errors during the Run are tolerated; more is a `FAIL`.            |
| `inject`             | Test-only. `true` makes the Run an Injected Run (see below). Default `false`.                 |

Later settings (laptop safety) are added as further keys and tables.

## CPU workloads

Each workload is one `stress-ng --verify` run using only stressors that check
their results, so silent corruption is a verification mismatch (`FAIL`), not
just load. Load-only stressors (`cache`, `memthrash`, `mcontend`) are not used.
Requires stress-ng 0.17 or later.

| Workload  | Exercises                                   | stress-ng stressors                                      |
| --------- | ------------------------------------------- | -------------------------------------------------------- |
| `integer` | integer/ALU                                 | `cpu` (all methods), `intmath`, `bitops`                 |
| `cache`   | cache coherency                             | `cacheline`, `l1cache`                                   |
| `fp-simd` | floating point and SIMD, SSE to AVX-512     | `fp`, `fma`, `vecmath`, `vecwide`, `vecfp`, `matrix`     |
| `mixed`   | CPU + cache + memory controller at once     | `cpu`, `cacheline`, `stream`, `vm` (2 instances, 25% of memory) |

stress-ng builds the FP/SIMD stressors for several instruction sets and runs
the widest the CPU has (SSE, AVX, AVX2 or AVX-512), so one Profile suits every
machine. Mismatches from every workload add up in
`errors.verification_mismatches`.

## Thermal rules

While tests run (CPU and RAM stages), the controller reads every hwmon
temperature sensor and the throttle flags each `thermal.poll_interval`:

* A sensor at or above `thermal.critical_celsius` kills the running test at
  once, runs no further test, and ends the Run with `ABORT`; `abort_reason`
  names the sensor and its reading. This holds even if a test had already
  found a fault. The critical temperature is the Profile's alone: sensors'
  own `temp*_crit` values are not used.
* Thermal throttling (the `thermal` or `prochot` throttle flag active) without
  reaching the critical temperature does not change the Verdict: the `final`
  Report gets a warning naming the hottest reading. Throttle flags that are
  `unknown` (e.g. under kernel lockdown) never produce a warning.

## Operator stop

Sending the controller `SIGTERM` or `SIGINT` is an operator stop (as init
does on shutdown, or Ctrl-C on a console). The running test is killed, no
further test runs, and the Run ends with `ABORT`, `abort_reason`
`operator stop: received SIGTERM` (or `SIGINT`). The `final` Report is still
delivered, with the usual retries, and the end-of-Run action is still taken.
A second `SIGTERM` or `SIGINT` kills the controller at once, without a `final`
Report: the Collector then times the Run out as `ABORT`.

## Injected Runs

`inject = true` proves that a machine's whole detection → `FAIL` → Report path
works, end to end, without faulty hardware. The tests run as usual; then the
controller treats one real verification result (the CPU stage's) as a
mismatch, so the Run counts it in `errors.verification_mismatches` and reaches
the Verdict `FAIL` exactly as it would for a genuine error. If a test cannot
complete, the Run is still `ABORT`.

Every Report of an Injected Run (`started` and `final`) carries
`"injected": true`; every other Run's Reports carry `"injected": false`. A
Collector should never count an Injected Run's `FAIL` against the machine.

The built-in `inject` Profile is a short Injected Run: boot with
`profile=inject`. A PXE server's own Profile may set `inject = true` too.

## RAM verification and ECC errors

RAM is verified from Linux in Stage B ([ADR-0002](adr/0002-unattended-ram-testing-in-stage-b.md)),
after the CPU stage, with `stressapptest` and then `memtester` as the Profile
sets. Linux cannot test the memory the kernel itself occupies.

| Finding                                                              | Verdict |
| -------------------------------------------------------------------- | ------- |
| A RAM tool reports a miscompare or failed test                       | `FAIL`  |
| Any uncorrected ECC error, during the Run or since boot              | `FAIL`  |
| More corrected ECC errors during the Run than `ecc.corrected_threshold` | `FAIL`  |
| A RAM tool cannot run or fails for a reason other than a fault found | `ABORT` (unless another stage found a fault) |

Miscompares add to `errors.verification_mismatches` in the `final` Report.
`first_failing_address` says where the first one was, in whichever forms the
tool gave: `physical_address` and `virtual_address` from `stressapptest` (no
physical address if it could not resolve one), or `buffer_offset` from
`memtester`, an offset into its own test buffer that does not map to a DIMM.

ECC error counts come from Linux EDAC, read as the tests start and as they
end. The `final` Report's `ecc` gives the errors during the Run (`corrected`,
`uncorrected`), those counted since boot before it (`corrected_before_run`,
`uncorrected_before_run`) and the `corrected_threshold` applied. A machine
without EDAC (non-ECC RAM, ECC disabled in firmware, or no EDAC driver) has
`ecc: {"exposed": false}` and no counts: unknown, not zero. An uncorrected
error often stops the machine outright; the Collector then gives the Run an
`ABORT` when its Heartbeats stop.

## End-of-Run action

Once the `final` Report is delivered, the controller runs the command named by
`end_of_run` (`poweroff`, `reboot` or `halt`) from `PATH`. It is taken whatever
the Verdict, including an `ABORT` for an invalid Profile (which uses the
default, `poweroff`). It is not taken if the `final` Report could not be
delivered. If the command fails, the controller exits non-zero.
