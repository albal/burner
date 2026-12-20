# The Collector

A **Collector** receives a Run's **Report** messages from the controller. Burner
ships a reference Collector, `burner-collector`, which writes every Report it
accepts to `<dir>/<run_id>/<seq>-<kind>.json`.

The controller POSTs Reports to `{report_url}/v1/reports`, where `report_url=`
comes from the kernel command line.

## Network placement: plain HTTP stays on the lane's own network

Plain HTTP is the default. Reports sent over plain HTTP are neither encrypted
nor authenticated, so **a Collector speaking plain HTTP must sit on the lane's
own network**, the isolated network the machines under test boot on. Never
expose it on a shared or routed network.

To reach a Collector anywhere else, use HTTPS.

## HTTPS

Start the reference Collector with a certificate and key:

    burner-collector -listen :8443 -dir reports \
        -tls-cert collector.pem -tls-key collector-key.pem

Then boot the machines with an `https://` `report_url=` and a `report_ca=` naming
the CA certificate (PEM) that signed the Collector's certificate, as a path on
the Stage B image:

    report_url=https://collector.lane:8443 report_ca=/etc/burner/report-ca.pem

With `report_ca=` the controller trusts **only** that CA for the Collector. If
the file cannot be read, the controller does not start the Run.

## When the Collector is unavailable

The controller retries each Report with increasing delays (1 s, doubling, up to
30 s between attempts) for **10 minutes**. If the `started` Report cannot be
delivered, the Run still goes ahead. If the `final` Report cannot be delivered,
the controller fills the console with the Verdict (green `PASS`, red
`FAIL`, yellow `ABORT`) and the Run ID, so an operator can record them by hand,
then runs `halt` (from `PATH`, as for the other end-of-Run actions) instead of
the Profile's end-of-Run action.
By then the Collector will already have timed the Run out as `ABORT`.

## Heartbeats and the missed-Heartbeat timeout

While a Run is testing, the controller sends a `heartbeat` Report every
Heartbeat interval with telemetry (hwmon temperatures, CPU frequencies and
throttle flags) and progress. Throttle flags are `active`, `inactive` or
`unknown`. Under kernel lockdown (Secure Boot) they are always `unknown`,
never guessed, while temperatures are still reported.

The `started` Report and every `heartbeat` Report carry the Profile's
Heartbeat settings as `heartbeat.interval_seconds` and `heartbeat.missed`. The
Collector starts watching a Run at its first Report of any kind, so a Run
whose `started` Report was lost is still timed out. If `missed` ×
`interval_seconds` (90 s until a Report gives the settings) pass with no Report
from the Run and no `final` Report has arrived, the reference Collector gives the Run an `ABORT` Verdict by writing
`<seq>-timeout.json`:

    {"schema_version": 1, "kind": "timeout", "run_id": "...", "verdict": "ABORT",
     "reason": "...", "last_report_at": "...", "timeout_seconds": 90, ...}

Reports that arrive after that are still stored, but the Run's Verdict stays
`ABORT`. The reference Collector keeps these timers in memory: if it restarts,
it forgets the Runs in flight.

A test tool still running after its planned duration plus the missed-Heartbeat
timeout is treated as hung: the controller stops sending Heartbeats, kills the
tool and sends a `final` Report with Verdict `ABORT`.
