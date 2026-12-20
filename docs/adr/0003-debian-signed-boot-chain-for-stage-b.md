# Stage B uses Debian's signed boot chain for Secure Boot

Rather than sign our own shim and get it reviewed for Microsoft signing, Stage B boots Debian's Microsoft-signed shim, GRUB and kernel with a Burner-built initramfs, which shim does not verify. This makes Stage B Debian-based (larger than the Alpine-class image the PRD imagined). Stage A (unsigned upstream Memtest86+) requires Secure Boot disabled.

## Consequences

Under Secure Boot the kernel's lockdown mode blocks raw MSR access, so throttle flags are unavailable; the Report records them as unknown rather than guessing. Temperatures via hwmon still work.
