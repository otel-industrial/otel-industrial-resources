// Package sysfstest builds fake sysfs trees for tests from a text manifest.
//
// Kernel paths contain ':' (pci0000:00, iio:device0), which Go module zips
// reject, so fake trees are committed as manifests and built at test time.
// testdata/mkfake.sh writes a manifest from a real /sys. One entry per line,
// paths relative to the tree root:
//
//	f <path> <content>   regular file; content is one line, written with "\n"
//	l <path> <target>    symlink to target, as the kernel reports it
//	d <path>             empty directory
//
// Blank lines and lines starting with '#' are ignored. Parent directories are
// created as needed.
package sysfstest

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Build creates the tree described by the manifest read from r under dir.
func Build(dir string, r io.Reader) error {
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if err := apply(dir, line); err != nil {
			return fmt.Errorf("sysfstest: line %d: %w", n, err)
		}
	}
	return sc.Err()
}

func apply(dir, line string) error {
	kind, rest, ok := strings.Cut(line, " ")
	if !ok || rest == "" {
		return fmt.Errorf("malformed entry %q", line)
	}
	path, arg, hasArg := strings.Cut(rest, " ")
	if filepath.IsAbs(path) {
		return fmt.Errorf("path %q is not relative", path)
	}
	if !filepath.IsLocal(path) {
		return fmt.Errorf("path %q leaves the tree", path)
	}
	full := filepath.Join(dir, path)
	switch kind {
	case "d":
		return os.MkdirAll(full, 0o755)
	case "f":
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		return os.WriteFile(full, []byte(arg+"\n"), 0o644)
	case "l":
		if !hasArg || arg == "" {
			return fmt.Errorf("symlink %q has no target", path)
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		return os.Symlink(arg, full)
	default:
		return fmt.Errorf("unknown entry %q", kind)
	}
}

// Materialize builds the manifest text in a new temporary directory and
// returns the directory. It fails the test on a malformed manifest.
func Materialize(t testing.TB, manifest string) string {
	t.Helper()
	dir := t.TempDir()
	if err := Build(dir, strings.NewReader(manifest)); err != nil {
		t.Fatalf("%v", err)
	}
	return dir
}
