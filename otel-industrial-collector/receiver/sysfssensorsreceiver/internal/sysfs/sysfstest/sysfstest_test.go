package sysfstest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuild(t *testing.T) {
	dir := t.TempDir()
	manifest := strings.Join([]string{
		"# a comment",
		"",
		"f devices/platform/coretemp.0/hwmon/hwmon7/name coretemp",
		"f devices/platform/coretemp.0/hwmon/hwmon7/temp1_label Package id 0",
		"f devices/platform/coretemp.0/hwmon/hwmon7/empty",
		"f devices/platform/coretemp.0/hwmon/hwmon7/blank ",
		"l devices/platform/coretemp.0/hwmon/hwmon7/device ../../../coretemp.0",
		"l class/hwmon/hwmon7 ../../devices/platform/coretemp.0/hwmon/hwmon7",
		"d devices/pci0000:00/empty",
	}, "\n")
	require.NoError(t, Build(dir, strings.NewReader(manifest)))

	hw := filepath.Join(dir, "devices/platform/coretemp.0/hwmon/hwmon7")
	for file, want := range map[string]string{
		"name":        "coretemp\n",
		"temp1_label": "Package id 0\n",
		"empty":       "\n",
		"blank":       "\n",
	} {
		b, err := os.ReadFile(filepath.Join(hw, file))
		require.NoError(t, err)
		assert.Equal(t, want, string(b), file)
	}

	target, err := os.Readlink(filepath.Join(hw, "device"))
	require.NoError(t, err)
	assert.Equal(t, "../../../coretemp.0", target)

	b, err := os.ReadFile(filepath.Join(dir, "class/hwmon/hwmon7/name"))
	require.NoError(t, err, "class link resolves into devices/")
	assert.Equal(t, "coretemp\n", string(b))

	fi, err := os.Stat(filepath.Join(dir, "devices/pci0000:00/empty"))
	require.NoError(t, err)
	assert.True(t, fi.IsDir())
}

func TestBuildErrors(t *testing.T) {
	for _, tc := range []struct {
		name, manifest, want string
	}{
		{"unknown kind", "x a b", `line 1: unknown entry "x"`},
		{"kind without space", "fname", `line 1: malformed entry "fname"`},
		{"missing path", "f ", `line 1: malformed entry "f "`},
		{"absolute path", "f /etc/passwd x", `line 1: path "/etc/passwd" is not relative`},
		{"escaping path", "\nd ../up", `line 2: path "../up" leaves the tree`},
		{"symlink without target", "l a", `line 1: symlink "a" has no target`},
		{"file over dir", "d a\nf a x", "line 2: "},
		{"dir under file", "f a x\nd a/b", "line 2: "},
		{"file under file", "f a x\nf a/b y", "line 2: "},
		{"link under file", "f a x\nl a/b c", "line 2: "},
		{"link twice", "l a b\nl a b", "line 2: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Build(t.TempDir(), strings.NewReader(tc.manifest))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestBuildReadError(t *testing.T) {
	err := Build(t.TempDir(), errReader{})
	require.ErrorIs(t, err, errRead)
}

var errRead = fmt.Errorf("read failed")

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errRead }

func TestMaterialize(t *testing.T) {
	dir := Materialize(t, "f name AC")
	b, err := os.ReadFile(filepath.Join(dir, "name"))
	require.NoError(t, err)
	assert.Equal(t, "AC\n", string(b))
}

type fatalTB struct {
	testing.TB
	msg string
}

func (f *fatalTB) Helper() {}

func (f *fatalTB) Fatalf(format string, args ...any) { f.msg = fmt.Sprintf(format, args...) }

func TestMaterializeFails(t *testing.T) {
	ft := &fatalTB{TB: t}
	Materialize(ft, "x bad")
	assert.Contains(t, ft.msg, `unknown entry "x"`)
}
