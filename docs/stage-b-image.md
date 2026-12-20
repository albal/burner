# The Stage B image (USB stick and CD)

`make iso` builds `dist/burner-<ver>.iso` in a container (`CONTAINER=docker`
or `podman`) from `image/`. Every package comes from one pinned
snapshot.debian.org date of Debian trixie (`image/Dockerfile`).

## Layout

One hybrid ISO serves both media. It has a GPT with:

| Partition | Contents                                                        |
| --------- | --------------------------------------------------------------- |
| 1         | the ISO 9660 file system: kernel, initramfs, boot menu          |
| 2         | the EFI System Partition (FAT), also the CD's El Torito image  |
| 3         | the Report partition: FAT32, label `BURNERRPT`, 64 MiB          |

The boot chain (ADR-0003):

```
ESP  EFI/BOOT/BOOTX64.EFI   Debian's Microsoft-signed shim
ESP  EFI/BOOT/grubx64.efi   Debian's signed GRUB (the CD build, gcdx64.efi.signed)
ESP  boot/grub/grub.cfg     a stub: finds the ISO 9660 file system, reads its menu
ISO  boot/grub/grub.cfg     the boot menu (image/grub.cfg)
ISO  burner/vmlinuz         Debian's signed kernel
ISO  burner/initrd.img      the Burner-built initramfs, which nothing verifies
ISO  .disk/burner-<ver>-<t> the marker file the stub and the menu search for
```

The kernel and initramfs are not on the ESP because a CD's El Torito image
must stay small (its load size is a 16-bit sector count). Booted from a CD,
Debian's CD GRUB reads `/boot/grub/grub.cfg` from the ISO 9660 file system
directly; booted from a USB stick, it reads the ESP's stub. The ISO also
carries a copy of the ESP's `EFI/` tree, for tools that make a USB stick by
copying files.

## The initramfs

The initramfs is the whole of Stage B; nothing is mounted as a root file
system. It holds busybox, kmod, stress-ng, stressapptest, memtester, the
`burner` controller and the kernel modules listed in `image/modules.list`,
with their dependencies. `image/init` (PID 1):

1. loads drivers by modalias, then `msr`, `cpuid`, `coretemp`, `k10temp`,
   `battery`, `ee1004`, `spd5118` and `i2c-dev` by name;
2. starts DHCP on every wired interface when `report_url=` or `profile=`
   is a URL;
3. without `report_url=`, mounts the partition labelled `BURNERRPT` at
   `report_dir=` (default `/mnt/burner-reports`);
4. runs `burner -root /`, copying its progress screen to every active
   console (VGA and serial).

`poweroff`, `reboot` and `halt` are `image/burner-end`, which unmounts the
Report partition and calls the kernel directly, as there is no init system.

On a CD, Linux reads no partition table, so a CD Run finds no Report
partition: without `report_url=` it runs, then halts showing its Verdict
(docs/usb-reports.md).

## Writing a USB stick

```
sudo dd if=burner-<ver>.iso of=/dev/sdX bs=4M conv=fsync
```

The Report partition is then partition 3 of the stick, readable on any PC.

## Test point 2

`make test-qemu` builds the ISO and boots copies of it in QEMU with OVMF
(`OVMF_CODE_4M.secboot.fd`, `OVMF_VARS_4M.ms.fd`: Secure Boot on, Microsoft
keys enrolled), with a reference Collector on the host. Each test adds its
own kernel parameters to its copy's boot menu, rewritten in place at the same
length (located with xorriso) so the copy is otherwise byte-for-byte the ISO,
and reaches the Collector at QEMU's user-network host address, 10.0.2.2.

- From USB: a `quick` Run delivers `started`, Heartbeats and a PASS `final`,
  then powers the machine off.
- From CD: a `quick` Run killed after its first Heartbeat is timed out as
  ABORT by the Collector.
- From USB without `report_url=`: an `inject` Run writes a FAIL `final`
  Report with `injected: true` to the stick's Report partition (read back
  with mtools).

Each checks that the kernel locked itself down because of Secure Boot. The
tests need `qemu-system-x86_64`, `ovmf`, `xorriso` and `mtools`; without
`/dev/kvm` they run, slowly.
CI runs them (`.github/workflows/ci.yml`).
