# Handoff: finishing Burner v1 on a Linux workstation

State as of 2026-12-20. Read this first when picking up the remaining work.

## Where things stand

- Spec: GitHub issue #1. Tickets #2–#11 (controller + reference Collector) are done on branch `burner-v1`, in PR #16 (ready for review; it closes #2–#11, not #1).
- Remaining: **#12** Bootable Stage B image (USB/CD) with QEMU tests → **#13** PXE bundle; **#14** Boot menu with Stage A (blocked by #12); **#15** Release pipeline and definition of done (blocked by everything). Read them with `gh issue view N -R albal/burner`.
- These were deferred because the original Mac (arm64) had no container runtime or QEMU.
- Branch for the new work from `burner-v1` (or from `main` once PR #16 is merged).
- **#12 is done** on branch `image-stage-b` (from `burner-v1`): `make iso` builds the ISO with Docker or Podman, and `make test-qemu` runs test point 2 (three QEMU/OVMF Secure Boot tests, about 14 minutes with KVM). See `docs/stage-b-image.md`. CI runs it in `.github/workflows/ci.yml`; that workflow has not yet run on GitHub.
- For #13: Debian's signed GRUB images are `gcdx64.efi.signed` (CD; prefix `/boot/grub`, used for USB/CD), `grubx64.efi.signed` (prefix `/EFI/debian`) and `grubnetx64.efi.signed` (netboot). Their prefixes are compiled in and not visible as plain strings; check the netboot one by booting it in QEMU (`-netdev user,tftp=...,bootfile=...`).

## Workstation setup (x86-64 Linux, Debian/Ubuntu names)

```
sudo apt install golang-go qemu-system-x86 ovmf podman xorriso mtools dosfstools
gh auth login
make test   # ~2 min; must pass before starting
make build  # static linux/amd64 burner + burner-collector into dist/linux-amd64/
```

Go must be ≥ 1.27 (go.mod); use the upstream tarball if the distro's is older. The `ovmf` package provides `OVMF_CODE_4M.secboot.fd` and `OVMF_VARS_4M.ms.fd` (Microsoft keys enrolled), needed to test Secure Boot with Debian's signed shim.

## Facts the image work must honour

- **Base on Debian trixie**, pinned via snapshot.debian.org (PRD §6). The CPU workloads need **stress-ng ≥ 0.17** (bookworm's 0.15 lacks some stressors). Also ship `stressapptest` and `memtester`.
- **Secure Boot (ADR-0003):** Debian's signed `shim`, `grub-efi-amd64-signed` and signed kernel, plus a Burner-built initramfs. Stage A (upstream Memtest86+, pinned, unmodified) needs Secure Boot off.
- **PXE path under Secure Boot** is shim → Debian's signed netboot GRUB → kernel, not iPXE. See `docs/research/kernel-cmdline.md` (the netboot GRUB config prefix is marked "verify").
- **Initramfs must:** load `coretemp`, `k10temp`, `msr`, `battery` and the EDAC/SPD (`ee1004`, `spd5118`) modules; mount the USB Report partition at `/mnt/burner-reports` (or `report_dir=`); run `burner` with `-root /`; provide `poweroff`, `reboot` and `halt` on PATH (the controller runs them as the end-of-Run action).
- **Kernel parameters** the controller reads: `profile=`, `report_url=`, `report_ca=`, `report_dir=` (docs/profiles.md, docs/collector.md, docs/usb-reports.md).
- **Release files:** `burner-<ver>.iso`, `burner-pxe-<ver>.tar.gz`, `SHA256SUMS`, plus GPL source (PRD §7).
- **Test point 2** (spec): QEMU + OVMF boots of the ISO and PXE bundle, with the reference Collector on the host. The definition of done: `quick` gives PASS, `inject` gives FAIL with `injected: true`, and a Run killed mid-way becomes ABORT at the Collector.

## Open decisions for the user

- **Lockdown and throttle flags:** research (`docs/research/telemetry.md`) found that kernel lockdown blocks only MSR *writes*; reads and the `thermal_throttle` counters still work. ADR-0003 and the code still report throttling as `unknown` under lockdown. Revisit before release.
- **Rules nobody asked for** that are now documented: an uncorrected ECC error counted before the Run starts gives FAIL; memtester's hang limit (30 min per GiB per loop) is an estimate; `report_dir=`, `technician` and the laptop `full` option are extras.

## Reference

- `docs/research/`: notes on real Linux interfaces (SMBIOS, SPD, EDAC, telemetry, tool output, kernel command line), researched from upstream sources, not tested on hardware.
- `GLOSSARY.md` for terms, `docs/adr/` for decisions, `PRD.md` v2.0 for requirements.
