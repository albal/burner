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
duration = "10m"        # required; how long the CPU stressors run (at least 1s)
```

Durations are Go duration strings: `90s`, `10m`, `1h30m`, `8h`.

| Setting              | Meaning                                                                                       |
| -------------------- | --------------------------------------------------------------------------------------------- |
| `name`, `version`    | Identify the Profile in every Report.                                                         |
| `end_of_run`         | What the machine does after its `final` Report is delivered (see below).                      |
| `heartbeat.interval` | How often the Run sends a Heartbeat.                                                          |
| `heartbeat.missed`   | How many Heartbeats the Collector may miss before it gives the Run an `ABORT` Verdict. Both Heartbeat settings are sent to the Collector in the `started` Report. |
| `cpu.duration`       | How long the CPU verification stage runs.                                                     |
| `inject`             | Test-only. `true` makes the Run an Injected Run (see below). Default `false`.                 |

Later settings (RAM, workloads, thresholds, laptop safety) are added as further
keys and tables.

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

## End-of-Run action

Once the `final` Report is delivered, the controller runs the command named by
`end_of_run` (`poweroff`, `reboot` or `halt`) from `PATH`. It is taken whatever
the Verdict, including an `ABORT` for an invalid Profile (which uses the
default, `poweroff`). It is not taken if the `final` Report could not be
delivered. If the command fails, the controller exits non-zero.
