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
