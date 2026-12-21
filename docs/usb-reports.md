# Reports on the USB stick and the progress screen

## Where Reports go

| Kernel command line         | Reports go to                                             |
| --------------------------- | --------------------------------------------------------- |
| `report_url=` given         | the Collector (see [collector.md](./collector.md))        |
| no `report_url=`            | the USB Report partition, mounted at `report_dir=`        |

`report_dir=` is the path where the USB Report partition is mounted. It
defaults to `/mnt/burner-reports`. Stage B's init mounts the USB stick's
writable Report partition there before it starts the controller; the
controller itself mounts nothing. (The controller reads the path relative to
its system-files root, `-root`, so tests point it at a fixture directory.)

The controller writes each Run's Reports the way the reference Collector
stores them:

```
/mnt/burner-reports/<run_id>/0001-started.json
/mnt/burner-reports/<run_id>/0002-final.json
/mnt/burner-reports/<run_id>/summary.txt
```

The JSON files are the same Report messages a Collector would receive.
Heartbeats are not written: nothing watches the partition during a Run.
`summary.txt` is a plain-text summary of the final Report: Verdict, abort
reason, Run ID, Profile, machine, elapsed time, error counts, ECC error counts
(or `not exposed`), the first failing address if RAM verification found one,
the laptop safety rules applied if the machine is a laptop, and warnings.
Each file is written atomically and synced, so the stick can be pulled once
the machine has powered off.

The end-of-Run action follows once the final Report is written. If it cannot
be written (no partition mounted, e.g. a CD-ROM boot, or the partition is
full or read-only), the Run still runs, then shows the full-screen Verdict
and Run ID and runs `halt` (exit code 2), as for an undeliverable Collector
Report.

## Progress screen

While a Run is in progress Stage B shows a read-only progress screen on the
controller's console (stdout): the Profile, the current test with its elapsed
and planned time, the Run's elapsed time, and every readable hwmon
temperature. It is updated as each test starts and on every Heartbeat
interval, then shows the Verdict.

Each update is a block of plain text appended below the last, no wider than 80
columns and with no escape sequences, so it reads the same on a VGA console
and on a serial console (`console=ttyS0,115200n8`).
