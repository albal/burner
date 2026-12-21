# Kernel command line: /proc/cmdline and boot-loader parameter passing (issues #2, #5, #10)

Sources: linux `lib/cmdline.c` (`next_arg`), `Documentation/admin-guide/kernel-parameters.rst`,
`init/main.c` behaviour, iPXE and GRUB docs.

## 1. /proc/cmdline
- One line: the full command line as given by the boot loader + `\n`. Readable by everyone (0444).
- Includes things the boot loader adds: GRUB prepends `BOOT_IMAGE=/vmlinuz-6.12.x-amd64` (or
  `BOOT_IMAGE=(tftp)/...`); the EFI stub/iPXE may leave `initrd=initrd.img`. Ignore unknown keys.
- Includes kernel-consumed params too (`console=ttyS0,115200n8`, `earlycon`, `quiet`, `lockdown=`...).
- Max length on x86: `COMMAND_LINE_SIZE` = **2048** bytes (doc: arch-dependent 256–4096). Truncation is silent.
- Example:
  `BOOT_IMAGE=/burner/vmlinuz profile=standard report_url=http://10.0.0.5:8080/ report_ca=/burner/ca.pem console=tty0 console=ttyS0,115200n8 quiet`

## 2. Kernel's own parsing rules (`next_arg`) — mirror them
- Tokens are separated by whitespace (`isspace`); leading/trailing spaces skipped.
- `key=value` split at the **first `=`**; token without `=` is a flag (value NULL), e.g. `earlycon`, `quiet`.
- **Double quotes** protect spaces: `param="spaces in here"` → key `param`, value `spaces in here`. A whole
  token may also be quoted: `"param=a b"`. Quotes are stripped from the value only if the value starts with
  `"`; an unbalanced quote runs to end of line. No backslash escapes; no single-quote handling.
- Hyphen and underscore are equivalent in *kernel* parameter names (`log_buf_len` == `log-buf-len`); this does
  NOT apply to our own params unless we implement it — pick one spelling (`report_url`) and document it.
- Parameters are case-sensitive. Repeated keys are allowed (`console=` commonly repeated): last-wins for our
  scalar params; keep all for `console`.
- Everything after a bare `--` goes to init's argv; the kernel doesn't interpret it.
- Unknown params (no `.` before `=`) are handed to init: those with `=` become **init's environment**
  (so `profile=quick` also appears as env `profile=quick` for /init), those without become init argv.
  Don't rely on that; read /proc/cmdline. (Unknown params also produce a dmesg line
  `Unknown kernel command line parameters "profile=quick report_url=...", will be passed to user space.`)

Go parser sketch:
```go
func parseCmdline(s string) map[string][]string {
  out := map[string][]string{}; s = strings.TrimSpace(s)
  for len(s) > 0 {
    i, inQ := 0, false
    for ; i < len(s); i++ { c := s[i]
      if c == '"' { inQ = !inQ; continue }
      if !inQ && (c == ' ' || c == '\t' || c == '\n') { break } }
    tok := s[:i]; s = strings.TrimLeft(s[i:], " \t\n")
    if tok == "--" { break }
    tok = strings.TrimPrefix(tok, `"`)            // whole-token quote
    k, v, hasEq := strings.Cut(tok, "=")
    if hasEq { v = strings.TrimSuffix(strings.TrimPrefix(v, `"`), `"`) }
    k = strings.TrimSuffix(k, `"`)
    out[k] = append(out[k], v) }                    // flags get ""
  return out }
```
Test cases: `profile=quick`, `report_url="http://h/x y"`, `earlycon`, repeated `console=`,
`BOOT_IMAGE=...` noise, trailing `\n`, empty value `report_url=` (treat as absent), and a URL containing `=`
(`report_url=http://h/p?a=b` → value `http://h/p?a=b` because the split is at the first `=`).

## 3. How PXE/USB boot configs pass params

### UEFI PXE under Secure Boot (Burner's Stage B path, ADR-0003)
DHCP `filename` → Debian's signed `shimx64.efi` → signed GRUB (netboot image `grubnetx64.efi.signed`
from Debian package `grub-efi-amd64-signed`, renamed to `grubx64.efi` next to shim) → GRUB fetches its
config over TFTP (Debian's netboot GRUB uses a built-in prefix under `/debian-installer/amd64/grub/` —
verify against the pinned package; `grub.cfg` can then `configfile` / `source` the Burner menu) →
```
menuentry 'Burner Stage B - standard' {
    linux  /burner/vmlinuz profile=standard report_url=http://10.0.0.5:8080/ console=tty0 console=ttyS0,115200n8
    initrd /burner/initrd.img
}
menuentry 'Burner Stage A - Memtest86+ (Secure Boot must be OFF)' {
    chainloader /burner/memtest86plus.efi
}
```
GRUB HTTP: `insmod http; linux (http,10.0.0.5)/burner/vmlinuz ...`.
GRUB script quoting: GRUB's shell strips its own quotes before passing args, and re-quotes arguments that
contain spaces when building the Linux command line. Characters `;`, `&`, `|`, `$`, `{`, `}`, `#` and spaces are
special in grub.cfg — quote or avoid them in URLs (`report_url='http://h/x?a=1&b=2'`). Recommendation: keep
values free of spaces; percent-encode if needed.

### iPXE (non-Secure-Boot labs, or a signed iPXE)
```
#!ipxe
dhcp
kernel http://10.0.0.5/burner/vmlinuz initrd=initrd.img profile=quick report_url=http://10.0.0.5:8080/ console=ttyS0,115200n8
initrd http://10.0.0.5/burner/initrd.img
boot
```
- Everything after the image URL on the `kernel`/`chain` line is the command line (`imgargs` can set it later).
- `initrd=<image name>` is needed for older UEFI kernels' EFI-stub initrd loading; kernels ≥ 5.8 with iPXE ≥
  1.21 use the LoadFile2 initrd protocol and don't need it (harmless to keep).
- iPXE expands `${var}` (e.g. `report_url=http://${next-server}:8080/`, `${net0/mac}`); quote with `"..."`
  only to protect spaces inside iPXE; iPXE passes the quotes' content, not the quotes.
- Unsigned iPXE cannot boot under Secure Boot unless shim-chained with a signed iPXE build.

### USB/CD (GRUB from the ESP)
Same `linux ... profile=... ` lines in `EFI/BOOT/grub.cfg`; no `report_url` ⇒ Reports to the USB Report
partition (PRD §2.3).

## 4. Fake machine
Fixture file `proc/cmdline` under the overridable root, e.g.
`BOOT_IMAGE=/burner/vmlinuz profile=quick report_url=http://127.0.0.1:18080/ console=ttyS0\n`.
Collector port chosen dynamically by the test and written into the fixture.
