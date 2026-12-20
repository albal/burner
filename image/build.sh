#!/bin/sh
# Builds the Stage B hybrid USB/CD ISO inside the builder container.
#   in:  /in/burner           the static controller binary
#        $VERSION             release version, for the file name
#        $SOURCE_DATE_EPOCH   timestamp for every file (reproducibility goal)
#   out: /out/burner-$VERSION.iso
set -eu

src=/src/image
: "${VERSION:?}" "${SOURCE_DATE_EPOCH:?}"
work=$(mktemp -d)
root=$work/initramfs
esp=$work/esp
kver=$(ls /lib/modules)

echo "== initramfs for kernel $kver"
mkdir -p "$root"/bin "$root"/sbin "$root"/usr/bin "$root"/usr/sbin "$root"/lib \
	"$root"/proc "$root"/sys "$root"/dev "$root"/run "$root"/tmp "$root"/mnt \
	"$root"/etc "$root"/usr/share/udhcpc

# busybox provides the shell and the small tools the init uses.
cp /bin/busybox "$root"/bin/busybox
for app in $(/bin/busybox --list); do
	case $app in poweroff|reboot|halt|busybox) continue ;; esac
	[ -e "$root/bin/$app" ] || ln -s busybox "$root/bin/$app"
done

# copy_bin copies a dynamically linked program and the libraries it needs.
copy_bin() {
	install -D -m 0755 "$1" "$root$1"
	ldd "$1" | awk '/=>/ {print $3} /^\t\/lib/ {print $1}' | while read -r lib; do
		[ -n "$lib" ] && [ -e "$lib" ] || continue
		[ -e "$root$lib" ] || install -D -m 0755 "$(readlink -f "$lib")" "$root$lib"
	done
}
for tool in stress-ng stressapptest memtester kmod; do copy_bin "$(command -v $tool)"; done
for t in modprobe insmod rmmod lsmod modinfo depmod; do ln -sf "$(command -v kmod)" "$root/sbin/$t"; done
# The loader path inside ldd's output varies; make sure /lib64 resolves too.
ln -s usr/lib64 "$root"/lib64 2>/dev/null || true
[ -e /lib64/ld-linux-x86-64.so.2 ] && install -D /lib64/ld-linux-x86-64.so.2 "$root"/usr/lib64/ld-linux-x86-64.so.2

install -m 0755 /in/burner "$root"/usr/bin/burner
install -m 0755 "$src"/init "$root"/init
install -m 0755 "$src"/burner-end "$root"/usr/sbin/burner-end
for action in poweroff reboot halt; do ln -s burner-end "$root/usr/sbin/$action"; done
install -m 0755 "$src"/udhcpc.script "$root"/usr/share/udhcpc/default.script
printf 'root:x:0:0:root:/:/bin/sh\n' > "$root"/etc/passwd
printf 'root:x:0:\n' > "$root"/etc/group
echo "$VERSION" > "$root"/etc/burner-version

# Kernel modules from modules.list, plus everything they depend on.
mods=/lib/modules/$kver
list=$work/modules
grep -v '^#' "$src"/modules.list | while read -r p; do
	[ -n "$p" ] || continue
	find "$mods/kernel/$p" -name '*.ko*'
done | sort -u > "$list"
while :; do
	n=$(wc -l < "$list")
	for m in $(cat "$list"); do
		for d in $(modinfo -F depends "$m" | tr , ' '); do
			modinfo -n -k "$kver" "$d" 2>/dev/null || true
		done
	done | grep '^/' | cat "$list" - | sort -u > "$list.new"
	mv "$list.new" "$list"
	[ "$(wc -l < "$list")" = "$n" ] && break
done
while read -r m; do install -D -m 0644 "$m" "$root$m"; done < "$list"
cp "$mods"/modules.order "$mods"/modules.builtin "$mods"/modules.builtin.modinfo "$root$mods"/
depmod -b "$root" "$kver"
echo "   $(wc -l < "$list") modules"

# A cpio archive in a fixed order with fixed timestamps.
find "$root" -exec touch -h -d "@$SOURCE_DATE_EPOCH" {} +
(cd "$root" && find . | LC_ALL=C sort | cpio -o -H newc -R 0:0 --reproducible --quiet) \
	| zstd -q -19 -T0 > "$work/initrd.img"
echo "   initrd $(du -h "$work/initrd.img" | cut -f1)"

echo "== EFI System Partition"
# Debian's Microsoft-signed shim loads Debian's signed GRUB (the CD build,
# whose prefix is /boot/grub); GRUB loads Debian's signed kernel and our
# initramfs, which nothing verifies (ADR-0003). The kernel, initramfs and
# menu live on the ISO 9660 file system, as a CD's El Torito image must stay
# small. Booted from a CD, GRUB reads the menu there directly; booted from a
# USB stick, it reads the ESP's stub, which finds the ISO 9660 file system by
# a marker file and reads the menu from it.
id=burner-$VERSION-$SOURCE_DATE_EPOCH
mkdir -p "$esp"/EFI/BOOT "$esp"/boot/grub
cp /usr/lib/shim/shimx64.efi.signed "$esp"/EFI/BOOT/BOOTX64.EFI
cp /usr/lib/grub/x86_64-efi-signed/gcdx64.efi.signed "$esp"/EFI/BOOT/grubx64.efi
cat > "$esp"/boot/grub/grub.cfg <<STUB
search --no-floppy --file --set=root /.disk/$id
set prefix=(\$root)/boot/grub
source \$prefix/grub.cfg
STUB
kib=$(du -sk "$esp" | cut -f1)
kib=$(( (kib + 1024) / 1024 * 1024 + 1024 ))
mkfs.vfat -C -n BURNER-EFI -i 00000001 --invariant "$work/esp.img" "$kib" >/dev/null
find "$esp" -exec touch -h -d "@$SOURCE_DATE_EPOCH" {} +
(cd "$esp" && MTOOLS_SKIP_CHECK=1 mcopy -s -m -i "$work/esp.img" EFI boot ::/)

echo "== Report partition"
# Written to on a USB stick; a CD has no partition table Linux reads, so a
# CD Run finds no Report partition and halts showing its Verdict.
mkfs.vfat -C -F 32 -n BURNERRPT -i 00000002 --invariant "$work/reports.img" 65536 >/dev/null
printf 'Burner writes each Run'"'"'s Reports here, one directory per Run ID.\r\n' > "$work/README.TXT"
touch -d "@$SOURCE_DATE_EPOCH" "$work/README.TXT"
MTOOLS_SKIP_CHECK=1 mcopy -m -i "$work/reports.img" "$work/README.TXT" ::/

echo "== ISO"
mkdir -p "$work/iso/.disk" "$work/iso/burner" "$work/iso/boot/grub"
sed -e "s/@VERSION@/$VERSION/g" -e "s/@ID@/$id/g" "$src"/grub.cfg > "$work/iso/boot/grub/grub.cfg"
echo "Burner $VERSION Stage B" > "$work/iso/.disk/info"
: > "$work/iso/.disk/$id"
cp "/boot/vmlinuz-$kver" "$work/iso/burner/vmlinuz"
cp "$work/initrd.img" "$work/iso/burner/initrd.img"
cp "$work/README.TXT" "$work/iso/README.TXT"
# A copy of the ESP tree, for tools that make a USB stick by copying files.
cp -r "$esp"/EFI "$work/iso/EFI"
find "$work/iso" -exec touch -h -d "@$SOURCE_DATE_EPOCH" {} +
out=/out/burner-$VERSION.iso
xorriso -as mkisofs -quiet -r -J -joliet-long -V BURNER \
	--modification-date="$(date -u -d "@$SOURCE_DATE_EPOCH" +%Y%m%d%H%M%S00)" \
	-append_partition 2 0xef "$work/esp.img" \
	-append_partition 3 0x0c "$work/reports.img" \
	-appended_part_as_gpt \
	-e --interval:appended_partition_2:all:: -no-emul-boot \
	-o "$out" "$work/iso"
echo "   $out $(du -h "$out" | cut -f1)"
