# Burner

Burner is a bootable hardware diagnostic suite that checks a machine's RAM and CPU before any OS is installed, and reports whether the hardware can be trusted.

## Language

**Stage**:
One of the two bootable payloads in Burner: Stage A (the bare-metal memory engine) or Stage B (the live Linux CPU/telemetry environment). Only one Stage runs per boot.
_Avoid_: Mode, payload, phase

**Run**:
One boot-to-Verdict execution of a single Stage.
_Avoid_: Session, job, test (for the whole execution)

**Pass**:
One complete iteration of a memory test sequence within a Run.
_Avoid_: Cycle, loop, sweep

**Verdict**:
The outcome of a Run: `PASS`, `FAIL` or `ABORT`.
_Avoid_: Result, status, pass/fail (as a lowercase noun)

**Profile**:
A named, versioned definition of what a Run does: which tests, for how long, the abort thresholds and the Verdict rules. Selected at boot.
_Avoid_: Config, preset, test plan

**Collector**:
The network service that receives Reports from Runs booted over PXE.
_Avoid_: Server, sink, ingest endpoint

**Report**:
The structured record of a Run: hardware inventory, test counters, telemetry and Verdict. Delivered to a Collector as `started`, Heartbeat and `final` messages.
_Avoid_: Log, results file, artifact

**Heartbeat**:
A periodic Report message proving a Run is still alive; a Run that misses enough Heartbeats is given an `ABORT` Verdict by the Collector.
_Avoid_: Ping, keepalive, status update

**Injected Run**:
A Run whose Profile deliberately corrupts a verification result to prove the `FAIL` path; always flagged as such in its Report.
_Avoid_: Fake failure, test failure

**Technician Profile**:
A Profile marked `technician = true`, meant for someone at the machine (USB or bench) rather than an unattended lane; it adds on-screen warnings but never prompts.
_Avoid_: Interactive profile, bench mode

**Stepped ramp-up**:
Running a heavy (AVX) workload at increasing part loads before full load, the default on a laptop.
_Avoid_: Warm-up, soft start
