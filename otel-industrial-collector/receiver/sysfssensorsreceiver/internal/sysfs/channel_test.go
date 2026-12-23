package sysfs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func quatChannel(t *testing.T, content string, pos int) Channel {
	t.Helper()
	p := filepath.Join(t.TempDir(), "in_rot_quaternion_raw")
	require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	return Channel{ID: "dev/rot", ValueFile: p, Values: 4, Position: pos, Scale: 2, Offset: 1}
}

func TestFileOnlyForMultiValue(t *testing.T) {
	c := quatChannel(t, "1 2 3 4\n", 0)
	require.Equal(t, c.ValueFile, c.File())

	single := Channel{ValueFile: "/x/temp1_input", Values: 0}
	require.Equal(t, "", single.File())
	one := Channel{ValueFile: "/x/y", Values: 1}
	require.Equal(t, "", one.File())
}

func TestReadAllAndPick(t *testing.T) {
	c := quatChannel(t, "1 2 3 4\n", 2)
	vals, err := c.ReadAll()
	require.NoError(t, err)
	require.Equal(t, []float64{1, 2, 3, 4}, vals)

	v, err := c.Pick(vals)
	require.NoError(t, err)
	require.InDelta(t, (3+1)*2, v, 1e-12) // (raw + Offset) * Scale

	// Pick agrees with Read.
	r, err := c.Read()
	require.NoError(t, err)
	require.InDelta(t, r, v, 1e-12)
}

func TestReadAllErrors(t *testing.T) {
	missing := Channel{ID: "dev/rot", ValueFile: filepath.Join(t.TempDir(), "nope"), Values: 4}
	_, err := missing.ReadAll()
	require.Error(t, err)

	short := quatChannel(t, "1 2 3\n", 0)
	_, err = short.ReadAll()
	require.ErrorContains(t, err, "want 4 values, got 3")

	bad := quatChannel(t, "1 2 x 4\n", 0)
	_, err = bad.ReadAll()
	require.Error(t, err)

	single := Channel{ID: "dev/t", ValueFile: "/x", Values: 0}
	_, err = single.ReadAll()
	require.ErrorContains(t, err, "not a multi-value channel")
}

func TestPickErrors(t *testing.T) {
	c := quatChannel(t, "1 2 3 4\n", 1)
	_, err := c.Pick([]float64{1, 2, 3})
	require.Error(t, err)
	_, err = c.Pick(nil)
	require.Error(t, err)

	c.Position = 4
	_, err = c.Pick([]float64{1, 2, 3, 4})
	require.Error(t, err)
	c.Position = -1
	_, err = c.Pick([]float64{1, 2, 3, 4})
	require.Error(t, err)

	single := Channel{ID: "dev/t", Values: 0}
	_, err = single.Pick([]float64{1})
	require.Error(t, err)
}

// Convert applies the channel's offset and scale to a raw value from a
// buffer scan, as Read does to a raw value from sysfs.
func TestConvert(t *testing.T) {
	c := Channel{Scale: 0.5, Offset: -10}
	require.Equal(t, 45.0, c.Convert(100))
	require.Equal(t, -5.0, c.Convert(0))
}

// ScanKey matches the keys iiobuf.Layout.Decode gives: the element name for
// an ordinary channel, element#i for a quaternion component in x y z w order.
func TestScanKey(t *testing.T) {
	require.Equal(t, "accel_x", Channel{Key: "accel_x", Axis: "x"}.ScanKey())
	require.Equal(t, "voltage1-voltage2", Channel{Key: "voltage1-voltage2"}.ScanKey())

	root := t.TempDir()
	dir := filepath.Join(root, "bus", "iio", "devices", "iio"+":device0")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "in_rot_quaternion_raw"), []byte("1 2 3 4\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "in_rot_quaternionaxis_raw"), []byte("1 2 3\n"), 0o600))
	chs, err := Discover(root, false, true)
	require.NoError(t, err)
	got := map[string]string{}
	for _, c := range chs {
		got[c.Key] = c.ScanKey()
	}
	require.Equal(t, map[string]string{
		"rot_quaternion_x": "rot_quaternion#0", "rot_quaternion_y": "rot_quaternion#1",
		"rot_quaternion_z": "rot_quaternion#2", "rot_quaternion_w": "rot_quaternion#3",
		"rot_quaternionaxis_x": "rot_quaternionaxis#0", "rot_quaternionaxis_y": "rot_quaternionaxis#1",
		"rot_quaternionaxis_z": "rot_quaternionaxis#2",
	}, got)
}
