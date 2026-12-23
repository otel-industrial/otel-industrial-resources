package sampler_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sampler"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(b)
}

func TestStateRecorderRestoresOriginals(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	writeFile(t, a, "0\n")
	writeFile(t, b, "\n")

	var s sampler.StateRecorder
	require.NoError(t, s.Write(a, "1"))
	require.NoError(t, s.Write(a, "2"), "a second write keeps the first original")
	require.NoError(t, s.Write(b, "trig"))
	require.Equal(t, "2", readFile(t, a))
	require.Equal(t, "trig", readFile(t, b))

	require.NoError(t, s.Restore())
	require.Equal(t, "0\n", readFile(t, a))
	require.Equal(t, "\n", readFile(t, b))

	// Restore forgets what it restored, so a second one writes nothing.
	writeFile(t, a, "changed")
	require.NoError(t, s.Restore())
	require.Equal(t, "changed", readFile(t, a))
}

// Restore goes in reverse write order and reports every failure. The
// joined errors show the order: b, written last, is restored first.
func TestStateRecorderRestoresInReverseOrder(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	writeFile(t, a, "0")
	writeFile(t, b, "0")
	var s sampler.StateRecorder
	require.NoError(t, s.Write(a, "1"))
	require.NoError(t, s.Write(b, "1"))
	require.NoError(t, os.Remove(a))
	require.NoError(t, os.Remove(b))

	err := s.Restore()
	require.Error(t, err)
	msg := err.Error()
	require.Contains(t, msg, a)
	require.Contains(t, msg, b)
	require.Less(t, strings.Index(msg, b), strings.Index(msg, a))
	_, statErr := os.Stat(a)
	require.ErrorIs(t, statErr, os.ErrNotExist, "restore does not create files")
}

func TestStateRecorderUnreadableFileIsNotWritten(t *testing.T) {
	var s sampler.StateRecorder
	missing := filepath.Join(t.TempDir(), "missing")
	require.Error(t, s.Write(missing, "1"))
	_, err := os.Stat(missing)
	require.ErrorIs(t, err, os.ErrNotExist, "write does not create files")
	require.NoError(t, s.Restore())
}

// A write that fails changed nothing, so it is not recorded and Restore has
// nothing to undo.
func TestStateRecorderFailedWriteIsNotRecorded(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write read-only files")
	}
	p := filepath.Join(t.TempDir(), "ro")
	writeFile(t, p, "0\n")
	require.NoError(t, os.Chmod(p, 0o444))

	var s sampler.StateRecorder
	require.Error(t, s.Write(p, "1"))
	require.NoError(t, s.Restore())
	require.Equal(t, "0\n", readFile(t, p))
}

// An attribute such as trigger/current_trigger with no trigger set reads as
// 0 bytes. Linux ignores a zero-length write to a sysfs attribute (the store
// is never called), so writing the empty original back would leave the
// attribute naming the trigger the sampler set, and then deleted. Restore
// writes "\n" for an empty original instead; the kernel strips it, which
// clears the attribute (as `echo > current_trigger` does). A fake regular
// file accepts "", so this checks the bytes written.
func TestStateRecorderRestoresAnEmptyOriginalAsANewline(t *testing.T) {
	dir := t.TempDir()
	cur, other := filepath.Join(dir, "current_trigger"), filepath.Join(dir, "enable")
	writeFile(t, cur, "")
	writeFile(t, other, "0")

	var s sampler.StateRecorder
	require.NoError(t, s.Write(cur, "sysfssensors-iio-device0"))
	require.NoError(t, s.Write(other, "1"))
	require.NoError(t, s.Restore())
	require.Equal(t, "\n", readFile(t, cur))
	require.Equal(t, "0", readFile(t, other), "other originals are written back byte for byte")
}
