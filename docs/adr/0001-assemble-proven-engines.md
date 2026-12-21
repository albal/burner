# Assemble proven test engines rather than write our own

Burner ships upstream Memtest86+ unmodified (pinned version) as Stage A, and drives existing open-source tools (`stress-ng --verify`, `stressapptest`) in Stage B. Burner's own code is the controller, the Profiles and the Report, not the test algorithms. Writing a bare-metal memory tester or SIMD verification kernels would cost years and produce something less trusted than tools with decades of field use.

## Considered Options

- **Fork Memtest86+** to add result export: deferred, see [ADR-0002](./0002-unattended-ram-testing-in-stage-b.md); revisit only if Stage B RAM coverage proves insufficient.
- **Prime95/mprime, y-cruncher**: well regarded, but their licences restrict redistribution in a GPL bundle.
