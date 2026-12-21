# The Stage B images (ISO and disk image)

`make images` builds two images in a container (`CONTAINER=docker` or
`podman`) from `image/`:

- `dist/burner-<ver>.iso`: a hybrid ISO, for a CD or a USB stick;
- `dist/burner-<ver>.img`: a raw GPT disk, for a USB stick or an internal disk.

Both hold the same kernel, initramfs and boot menu. Every package comes from one pinned
snapshot.debian.org date of Debian trixie (`image/Dockerfile`).

## ISO layout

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

## Disk image layout

| Partition | Contents                                                          |
| --------- | ----------------------------------------------------------------- |
| 1         | the EFI System Partition (FAT32): the whole boot chain, menu, kernel and initramfs |
| 2         | the Report partition: FAT32, label `BURNERRPT`, 64 MiB            |

The files have the paths they have on the ISO, and the ESP's
`boot/grub/grub.cfg` is the boot menu itself, not a stub. Use this image for
an internal disk (SATA or NVMe), and for a USB stick when the firmware does
not boot the hybrid ISO. The partition table assumes 512-byte sectors.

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

## Writing a USB stick or disk

This erases the whole target. Check the device name with `lsblk` first, and
write to the disk (`/dev/sdX`, `/dev/nvme0n1`), not to a partition.

```
sudo dd if=burner-<ver>.img of=/dev/sdX bs=4M conv=fsync status=progress
```

`burner-<ver>.iso` is written to a USB stick the same way. The Report
partition is then partition 2 (disk image) or 3 (ISO), readable on any PC.

The machine must boot by UEFI. Use one Burner medium at a time: Reports go to
the first partition labelled `BURNERRPT` that Linux finds.

## Releasing

Pushing a tag `v<ver>` runs `.github/workflows/release.yml`: it runs both test
points, then publishes a GitHub release with `burner-<ver>.iso`,
`burner-<ver>.img` and `SHA256SUMS`. A tag with a hyphen (`v1.0.0-rc1`) makes
a pre-release. Started by hand from the Actions tab, the workflow builds and
tests the same files but only keeps them as a workflow artifact.

```
git tag v1.0.0 && git push origin v1.0.0
```

## Test point 2

`make test-qemu` builds both images and boots copies of them in QEMU with OVMF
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
- From the disk image, as a USB stick, a SATA disk and an NVMe disk: the same
  `inject` Run, with its Reports on the image's Report partition.

Each checks that the kernel locked itself down because of Secure Boot. The
tests need `qemu-system-x86_64`, `ovmf`, `xorriso` and `mtools`; without
`/dev/kvm` they run, slowly.
CI runs them (`.github/workflows/ci.yml`).
