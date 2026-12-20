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
the controller halts and fills the console with the Verdict (green `PASS`, red
`FAIL`, yellow `ABORT`) and the Run ID, so an operator can record them by hand.
By then the Collector will already have timed the Run out as `ABORT`.
