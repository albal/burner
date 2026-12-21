# Unattended RAM testing runs in Stage B, not Stage A

Upstream Memtest86+ cannot export results, so on the unattended PXE line RAM is tested from Linux inside Stage B (e.g. `stressapptest`, `memtester`) and folded into a single Verdict. Stage A stays on the boot menu for technicians only. We accept that Linux cannot test the memory the kernel itself occupies (roughly 1–2% of RAM) in exchange for a machine-readable result without forking Memtest86+.
