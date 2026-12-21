// Package sysroot reads the machine's system files (procfs, sysfs, SMBIOS)
// relative to an overridable root, so the controller can run against a fake
// machine in tests. On a real machine the root is "/".
package sysroot

import (
	"os"
	"path/filepath"
	"strings"
)

// Root is the directory the machine's system files are read from.
type Root string

// ReadFile reads a system file by its absolute path on the machine, e.g.
// "/proc/cmdline".
func (r Root) ReadFile(path string) ([]byte, error) {
	return os.ReadFile(filepath.Join(string(r), filepath.FromSlash(path)))
}

// Glob returns the machine paths (e.g. "/sys/bus/i2c/devices/0-0050")
// matching a filepath.Match pattern given as a machine path, in lexical order.
func (r Root) Glob(pattern string) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(string(r), filepath.FromSlash(pattern)))
	if err != nil {
		return nil, err
	}
	prefix := filepath.Clean(string(r))
	for i, m := range matches {
		rel, err := filepath.Rel(prefix, m)
		if err != nil {
			return nil, err
		}
		matches[i] = "/" + filepath.ToSlash(rel)
	}
	return matches, nil
}

// Cmdline reads and parses the kernel command line from /proc/cmdline.
func (r Root) Cmdline() (Cmdline, error) {
	data, err := r.ReadFile("/proc/cmdline")
	if err != nil {
		return nil, err
	}
	return ParseCmdline(string(data)), nil
}

// Cmdline is a parsed kernel command line: parameter name to value. Bare
// flags (no "=") map to "". If a parameter repeats, the last value wins, as
// for most kernel parameters.
type Cmdline map[string]string

// Get returns a parameter's value and whether it was present.
func (c Cmdline) Get(name string) (string, bool) {
	v, ok := c[name]
	return v, ok
}

// ParseCmdline splits a kernel command line into parameters. Double quotes
// group spaces into one parameter and are removed, as the kernel does.
func ParseCmdline(s string) Cmdline {
	c := Cmdline{}
	var word strings.Builder
	inQuote, inWord := false, false
	flush := func() {
		if inWord {
			name, value, _ := strings.Cut(word.String(), "=")
			c[name] = value
		}
		word.Reset()
		inWord = false
	}
	for _, ch := range s {
		switch {
		case ch == '"':
			inQuote = !inQuote
			inWord = true
		case !inQuote && (ch == ' ' || ch == '\t' || ch == '\n'):
			flush()
		default:
			word.WriteRune(ch)
			inWord = true
		}
	}
	flush()
	return c
}
