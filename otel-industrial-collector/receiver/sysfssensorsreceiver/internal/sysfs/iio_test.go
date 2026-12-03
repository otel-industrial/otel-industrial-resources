package sysfs

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sysfs/sysfstest"
)

func manifestRoot(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("../../testdata/sysfs", name))
	require.NoError(t, err)
	return sysfstest.Materialize(t, string(b))
}

// iioDevice builds a root with a single linked IIO device named "dev" under
// devices/platform/dev0 holding the given files (file name to content).
func iioDevice(t *testing.T, files map[string]string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("l bus/iio/devices/iio:device0 ../../../devices/platform/dev0/iio:device0\n")
	b.WriteString("f devices/platform/dev0/iio:device0/name dev\n")
	for n, c := range files {
		fmt.Fprintf(&b, "f devices/platform/dev0/iio:device0/%s %s\n", n, c)
	}
	return sysfstest.Materialize(t, b.String())
}

func iioDiscover(t *testing.T, root string) []Channel {
	t.Helper()
	chs, err := Discover(root, false, true)
	require.NoError(t, err)
	return chs
}

func iioKeys(chs []Channel) []string {
	var out []string
	for _, c := range chs {
		out = append(out, c.Key)
	}
	return out
}

func iioValue(t *testing.T, chs []Channel, key string) float64 {
	t.Helper()
	for _, c := range chs {
		if c.Key == key {
			v, err := c.Read()
			require.NoError(t, err, key)
			return v
		}
	}
	require.Failf(t, "channel not found", "%s in %v", key, iioKeys(chs))
	return 0
}

func TestIIOKernelTypes(t *testing.T) {
	deg := math.Pi / 180
	tests := []struct {
		typ        string
		factor     float64
		cumulative bool
	}{
		{"voltage", 0.001, false},
		{"current", 0.001, false},
		{"power", 0.001, false},
		{"accel", 1, false},
		{"anglvel", 1, false},
		{"magn", 0.0001, false},
		{"illuminance", 1, false},
		{"intensity", 1, false},
		{"proximity", 1, false},
		{"temp", 0.001, false},
		{"incli", deg, false},
		{"rot", deg, false},
		{"angl", 1, false},
		{"capacitance", 1e-9, false},
		{"altvoltage", 0.001, false},
		{"cct", 1, false},
		{"pressure", 1000, false},
		{"humidityrelative", 1e-5, false},
		{"activity", 0.01, false},
		{"steps", 1, true},
		{"energy", 1, true},
		{"distance", 1, false},
		{"velocity", 1, false},
		{"concentration", 0.01, false},
		{"resistance", 1, false},
		{"ph", 1, false},
		{"uvindex", 1, false},
		{"electricalconductivity", 1, false},
		{"count", 1, true},
		{"gravity", 1, false},
		{"positionrelative", 1e-5, false},
		{"phase", 1, false},
		{"massconcentration", 1e-6, false},
		{"deltaangl", 1, false},
		{"deltavelocity", 1, false},
		{"colortemp", 1, false},
		{"chromaticity", 1, false},
		{"attention", 0.01, false},
		{"altcurrent", 0.001, false},
		{"coverage", 0.01, false},
		{"volumeflow", 1, false},
		{"frequency", 1, false},
	}
	// 42 emitted types here, plus timestamp and index (skipped) and the
	// quaternion row of rot (TestIIOQuaternion) make the 44 of the table.
	require.Len(t, tests, 42)
	for _, tt := range tests {
		t.Run(tt.typ, func(t *testing.T) {
			chs := iioDiscover(t, iioDevice(t, map[string]string{"in_" + tt.typ + "_raw": "1000"}))
			require.Len(t, chs, 1)
			c := chs[0]
			assert.Equal(t, IIO, c.Subsystem)
			assert.Equal(t, tt.typ, c.Type)
			assert.Equal(t, tt.typ, c.Key)
			assert.Equal(t, "platform/dev0/"+tt.typ, c.ID)
			assert.Equal(t, tt.cumulative, c.Cumulative)
			assert.InDelta(t, tt.factor, c.Scale, 1e-15)
			v, err := c.Read()
			require.NoError(t, err)
			assert.InDelta(t, 1000*tt.factor, v, 1e-9)
		})
	}
}

func TestIIONotEmittedTypes(t *testing.T) {
	for _, typ := range []string{"timestamp", "index"} {
		chs := iioDiscover(t, iioDevice(t, map[string]string{"in_" + typ + "_raw": "5"}))
		assert.Empty(t, chs, typ)
	}
}

func TestIIORotModifiers(t *testing.T) {
	deg := math.Pi / 180
	for mod, want := range map[string]float64{
		"pitch": deg, "yaw": deg, "roll": deg,
		"from_north_magnetic": deg, "from_north_true": deg,
		"from_north_magnetic_tilt_comp": deg, "from_north_true_tilt_comp": deg,
	} {
		chs := iioDiscover(t, iioDevice(t, map[string]string{"in_rot_" + mod + "_raw": "180"}))
		require.Len(t, chs, 1, mod)
		assert.Equal(t, mod, chs[0].Modifier)
		assert.Equal(t, "", chs[0].Axis)
		assert.InDelta(t, 180*want, iioValue(t, chs, "rot_"+mod), 1e-12, mod)
	}
}

func TestIIOQuaternion(t *testing.T) {
	// Component order is "x y z w" (sysfs-bus-iio, in_rot_quaternion_raw).
	chs := iioDiscover(t, iioDevice(t, map[string]string{"in_rot_quaternion_raw": "1 2 3 4"}))
	require.Len(t, chs, 4)
	for i, axis := range []string{"x", "y", "z", "w"} {
		c := chs[i]
		assert.Equal(t, axis, c.Axis)
		assert.Equal(t, "quaternion", c.Modifier)
		assert.Equal(t, "rot", c.Type)
		assert.Equal(t, "rot_quaternion_"+axis, c.Key)
		assert.Equal(t, "platform/dev0/rot_quaternion_"+axis, c.ID)
		assert.Equal(t, 1.0, c.Scale)
		assert.False(t, c.Cumulative)
		v, err := c.Read()
		require.NoError(t, err)
		assert.Equal(t, float64(i+1), v)
	}
}

func TestIIOQuaternionAxis(t *testing.T) {
	chs := iioDiscover(t, iioDevice(t, map[string]string{"in_rot_quaternionaxis_raw": "5 6 7"}))
	require.Len(t, chs, 3)
	for i, axis := range []string{"x", "y", "z"} {
		assert.Equal(t, axis, chs[i].Axis)
		assert.Equal(t, "quaternionaxis", chs[i].Modifier)
		assert.Equal(t, float64(i+5), iioValue(t, chs, "rot_quaternionaxis_"+axis))
	}
}

func TestIIOQuaternionReadErrors(t *testing.T) {
	root := iioDevice(t, map[string]string{"in_rot_quaternion_raw": "1 2 3 4"})
	chs := iioDiscover(t, root)
	require.Len(t, chs, 4)
	file := chs[0].ValueFile

	require.NoError(t, os.WriteFile(file, []byte("1 2\n"), 0o644))
	_, err := chs[3].Read()
	assert.ErrorContains(t, err, "4 values")

	require.NoError(t, os.WriteFile(file, []byte("1 2 3 w\n"), 0o644))
	_, err = chs[3].Read()
	assert.Error(t, err)
	_, err = chs[0].Read()
	assert.NoError(t, err)

	require.NoError(t, os.Remove(file))
	_, err = chs[0].Read()
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestIIOAxisAndModifier(t *testing.T) {
	tests := []struct {
		body, axis, modifier string
	}{
		{"accel_x", "x", ""},
		{"accel_y", "y", ""},
		{"accel_z", "z", ""},
		{"accel_x&y", "", "x&y"},
		{"accel_x|y|z", "", "x|y|z"},
		{"accel_sqrt(x^2+y^2+z^2)", "", "sqrt(x^2+y^2+z^2)"},
		{"accel_x^2+y^2+z^2", "", "x^2+y^2+z^2"},
		{"accel_linear_x", "", "linear_x"},
		{"intensity_ir", "", "ir"},
		{"intensity2_both", "", "both"},
		{"temp_ambient", "", "ambient"},
		{"temp1_object", "", "object"},
		{"concentration_co2", "", "co2"},
		{"massconcentration_pm2p5", "", "pm2p5"},
		{"activity_running", "", "running"},
		{"altvoltage_rms", "", "rms"},
	}
	for _, tt := range tests {
		t.Run(tt.body, func(t *testing.T) {
			chs := iioDiscover(t, iioDevice(t, map[string]string{"in_" + tt.body + "_raw": "1"}))
			require.Len(t, chs, 1)
			assert.Equal(t, tt.axis, chs[0].Axis)
			assert.Equal(t, tt.modifier, chs[0].Modifier)
			assert.Equal(t, tt.body, chs[0].Key)
		})
	}
}

func TestIIOIndexAndDifferential(t *testing.T) {
	chs := iioDiscover(t, iioDevice(t, map[string]string{
		"in_voltage1-voltage3_raw": "10",
		"in_voltage1-voltage2_raw": "10",
		"in_voltage1_raw":          "10",
		"in_voltage10_raw":         "10",
		"in_voltage2_raw":          "10",
		"in_voltage_raw":           "10",
	}))
	// Differential channels have no modifier: Key keeps the kernel's name and
	// Index is "<positive>-<negative>" (industrialio-core.c,
	// __iio_chan_prefix_emit).
	assert.Equal(t, []string{"voltage", "voltage1", "voltage1-voltage2", "voltage1-voltage3", "voltage2", "voltage10"}, iioKeys(chs))
	d := chs[2]
	assert.Equal(t, "voltage", d.Type)
	assert.Equal(t, "1-2", d.Index)
	assert.Equal(t, "", d.Modifier)
	assert.Equal(t, "", d.Axis)
	assert.Equal(t, "platform/dev0/voltage1-voltage2", d.ID)
	assert.Equal(t, "", chs[0].Index)
	assert.Equal(t, "10", chs[5].Index)
}

func TestIIOScaleAndOffset(t *testing.T) {
	chs := iioDiscover(t, iioDevice(t, map[string]string{
		// own scale and offset win over the shared ones
		"in_temp0_raw":    "100",
		"in_temp0_scale":  "2",
		"in_temp0_offset": "10",
		"in_temp_scale":   "5",
		"in_temp_offset":  "50",
		// shared only
		"in_temp1_raw": "100",
		// shared by type for modified channels
		"in_accel_x_raw": "4",
		"in_accel_y_raw": "6",
		"in_accel_scale": "0.5",
		// absent: scale 1, offset 0
		"in_distance_raw": "9",
		// differential shared scale
		"in_voltage1-voltage2_raw": "1000",
		"in_voltage-voltage_scale": "0.5",
		// own scale of a modified channel
		"in_magn_x_raw":   "10",
		"in_magn_x_scale": "3",
		"in_magn_scale":   "99",
	}))
	assert.InDelta(t, (100+10)*2*0.001, iioValue(t, chs, "temp0"), 1e-12)
	assert.InDelta(t, (100+50)*5*0.001, iioValue(t, chs, "temp1"), 1e-12)
	assert.InDelta(t, 2.0, iioValue(t, chs, "accel_x"), 1e-12)
	assert.InDelta(t, 3.0, iioValue(t, chs, "accel_y"), 1e-12)
	assert.InDelta(t, 9.0, iioValue(t, chs, "distance"), 1e-12)
	assert.InDelta(t, 1000*0.5*0.001, iioValue(t, chs, "voltage1-voltage2"), 1e-12)
	assert.InDelta(t, 10*3*0.0001, iioValue(t, chs, "magn_x"), 1e-12)
	for _, c := range chs {
		if c.Key == "temp0" {
			assert.Equal(t, 10.0, c.Offset)
		}
		if c.Key == "distance" {
			assert.Equal(t, 0.0, c.Offset)
		}
	}
}

func TestIIOInputOverRaw(t *testing.T) {
	chs := iioDiscover(t, iioDevice(t, map[string]string{
		"in_illuminance_raw":    "1",
		"in_illuminance_input":  "250",
		"in_illuminance_scale":  "99",
		"in_illuminance_offset": "99",
	}))
	require.Len(t, chs, 1)
	assert.Equal(t, "in_illuminance_input", filepath.Base(chs[0].ValueFile))
	assert.Equal(t, 1.0, chs[0].Scale)
	assert.Equal(t, 0.0, chs[0].Offset)
	assert.Equal(t, 250.0, iioValue(t, chs, "illuminance"))

	// Processed values are still converted to the semconv unit.
	chs = iioDiscover(t, iioDevice(t, map[string]string{
		"in_temp_input": "21500",
		"in_temp_scale": "7",
	}))
	assert.InDelta(t, 21.5, iioValue(t, chs, "temp"), 1e-12)
}

func TestIIOSkips(t *testing.T) {
	chs := iioDiscover(t, iioDevice(t, map[string]string{
		"out_voltage0_raw":                      "1",
		"in_temp_peak_raw":                      "1",
		"in_temp_trough_raw":                    "1",
		"in_temp_mean_raw":                      "1",
		"in_voltage0_quadrature_correction_raw": "1",
		"in_accel_x_peak_raw":                   "1",
		"in_accel_y_peak_raw":                   "1",
		"in_accel_z_peak_raw":                   "1",
		"in_accel_x_mean_raw":                   "1",
		"in_accel_xyz_squared_peak_raw":         "1",
		"in_accel_x_trough_raw":                 "1",
		"in_accel_x_peak_scale":                 "1",
		"in_temp_peak_scale":                    "1",
		"in_accel_scale_available":              "1 2",
		"in_accel_x_calibbias":                  "1",
		"in_accel_x_calibscale":                 "1",
		"in_accel_sampling_frequency":           "1",
		"sampling_frequency":                    "1",
		"in_foo_raw":                            "1",
		"in_voltage0_scale":                     "1",
		"in_voltage1_offset":                    "1",
		"in_voltage_raw_available":              "1",
		"in_voltage_label":                      "x",
		"in_raw":                                "1",
		"in_temp0":                              "1",
		"in_temperature_raw":                    "1",
		"in_angl-angl_raw_":                     "1",
		"in_voltage1-temp2_raw":                 "1",
		"in_voltage1-voltage_raw":               "1",
		"in_temp1x_raw":                         "1",
	}))
	assert.Empty(t, iioKeys(chs))
}

func TestIIOScaleOffsetUnreadable(t *testing.T) {
	root := iioDevice(t, map[string]string{
		"in_temp_raw":       "1",
		"in_temp_scale":     "fast",
		"in_accel_x_raw":    "1",
		"in_accel_y_raw":    "1",
		"in_accel_y_offset": "up",
		"in_distance_raw":   "3",
	})
	chs, err := Discover(root, false, true)
	require.Error(t, err)
	assert.ErrorContains(t, err, "in_temp_scale")
	assert.ErrorContains(t, err, "in_accel_y_offset")
	// Channels whose scale or offset can't be read are left out, the others stay.
	assert.Equal(t, []string{"accel_x", "distance"}, iioKeys(chs))
}

func TestIIOReadErrors(t *testing.T) {
	root := iioDevice(t, map[string]string{"in_temp_raw": "oops", "in_distance_raw": "1"})
	chs := iioDiscover(t, root)
	require.Len(t, chs, 2)
	_, err := chs[1].Read()
	assert.ErrorContains(t, err, "in_temp_raw")
	require.NoError(t, os.Remove(chs[0].ValueFile))
	_, err = chs[0].Read()
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestIIOTranscribedDrivers(t *testing.T) {
	chs := iioDiscover(t, manifestRoot(t, "iio-i2c.txt"))
	require.Len(t, chs, 4)

	// ID order follows the resolved device path.
	var ids []string
	for _, c := range chs {
		ids = append(ids, c.ID)
	}
	p := "pci0000:00/0000:00:15.0/i2c_designware.0/i2c-1/"
	assert.Equal(t, []string{
		p + "1-005d/pressure",
		p + "1-005d/temp",
		p + "1-005f/humidityrelative",
		p + "1-005f/temp",
	}, ids)
	assert.Equal(t, "lps25h", chs[0].DeviceName)
	assert.Equal(t, "hts221", chs[2].DeviceName)

	// lps25h: kPa to Pa, and millidegrees to Cel.
	assert.InDelta(t, 4096000*0.000024414*1000, iioValue(t, chs[:2], "pressure"), 1e-6)
	assert.InDelta(t, 100000, iioValue(t, chs[:2], "pressure"), 0.5)
	assert.InDelta(t, (100+20400)*2.083333333*0.001, iioValue(t, chs[:2], "temp"), 1e-9)
	assert.InDelta(t, 42.708, iioValue(t, chs[:2], "temp"), 1e-3)

	// hts221: milli-percent to a ratio, and millidegrees to Cel.
	assert.InDelta(t, 0.5078125, iioValue(t, chs[2:], "humidityrelative"), 1e-9)
	assert.InDelta(t, 23.5, iioValue(t, chs[2:], "temp"), 1e-9)
}

func TestIIOTranscribedDummy(t *testing.T) {
	chs := iioDiscover(t, manifestRoot(t, "iio-dummy.txt"))
	assert.Equal(t, []string{
		"accel_x", "accel_y", "accel_z",
		"activity_running", "activity_walking",
		"steps",
		"voltage0", "voltage1-voltage2", "voltage3-voltage4",
	}, iioKeys(chs))
	for _, c := range chs {
		assert.Equal(t, "virtual/iio_dummy_part_no0/"+c.Key, c.ID, "no parent device")
		assert.Equal(t, "iio_dummy_part_no0", c.DeviceName)
	}
	assert.InDelta(t, (1000+7)*0.001333*0.001, iioValue(t, chs, "voltage0"), 1e-12)
	assert.InDelta(t, 2000*0.000001344*0.001, iioValue(t, chs, "voltage1-voltage2"), 1e-15)
	assert.InDelta(t, 3000*0.000001344*0.001, iioValue(t, chs, "voltage3-voltage4"), 1e-15)
	assert.Equal(t, 10.0, iioValue(t, chs, "accel_x"))
	assert.Equal(t, 30.0, iioValue(t, chs, "accel_z"))
	assert.InDelta(t, 0.30, iioValue(t, chs, "activity_running"), 1e-12)
	assert.InDelta(t, 0.65, iioValue(t, chs, "activity_walking"), 1e-12)
	assert.Equal(t, 4242.0, iioValue(t, chs, "steps"))
	for _, c := range chs {
		assert.Equal(t, c.Key == "steps", c.Cumulative, c.Key)
	}
}

func TestIIOTranscribedMisc(t *testing.T) {
	chs := iioDiscover(t, manifestRoot(t, "iio-misc.txt"))
	var ids []string
	for _, c := range chs {
		ids = append(ids, c.ID)
	}
	assert.Equal(t, []string{
		"platform/light/illuminance",
		"platform/light/intensity_ir",
		"platform/orient/rot_quaternion_x",
		"platform/orient/rot_quaternion_y",
		"platform/orient/rot_quaternion_z",
		"platform/orient/rot_quaternion_w",
		"platform/orient/rot_yaw",
		"virtual/unnamed/temp",
	}, ids)
	assert.Equal(t, 250.0, iioValue(t, chs, "illuminance"))
	assert.Equal(t, 321.0, iioValue(t, chs, "intensity_ir"))
	assert.Equal(t, "ir", find(t, chs, "light", "intensity_ir").Modifier)
	assert.InDelta(t, 0.707107, iioValue(t, chs, "rot_quaternion_w"), 1e-12)
	assert.Equal(t, 0.0, iioValue(t, chs, "rot_quaternion_y"))
	assert.InDelta(t, math.Pi/2, iioValue(t, chs, "rot_yaw"), 1e-12)
	assert.InDelta(t, 21.5, iioValue(t, chs, "temp"), 1e-12)
	assert.Equal(t, "", find(t, chs, "", "temp").DeviceName)
}

func TestIIOIdentity(t *testing.T) {
	tests := []struct {
		name     string
		manifest string
		want     []string
	}{
		{
			name: "two devices sharing a parent get their names",
			manifest: `
l bus/iio/devices/iio:device0 ../../../devices/platform/p/iio:device0
l bus/iio/devices/iio:device1 ../../../devices/platform/p/iio:device1
f devices/platform/p/iio:device0/name accel
f devices/platform/p/iio:device0/in_temp_raw 1
f devices/platform/p/iio:device1/name gyro
f devices/platform/p/iio:device1/in_temp_raw 1
`,
			want: []string{"platform/p/accel/temp", "platform/p/gyro/temp"},
		},
		{
			name: "same name and parent are numbered in numeric order",
			manifest: `
l bus/iio/devices/iio:device10 ../../../devices/platform/p/iio:device10
l bus/iio/devices/iio:device2 ../../../devices/platform/p/iio:device2
f devices/platform/p/iio:device10/name adc
f devices/platform/p/iio:device10/in_temp_raw 10
f devices/platform/p/iio:device2/name adc
f devices/platform/p/iio:device2/in_temp_raw 2
`,
			want: []string{"platform/p/adc/1/temp", "platform/p/adc/2/temp"},
		},
		{
			name: "virtual devices with one name",
			manifest: `
f bus/iio/devices/iio:device0/name sim
f bus/iio/devices/iio:device0/in_temp_raw 1
`,
			want: []string{"virtual/sim/temp"},
		},
		{
			name: "virtual devices sharing a name are numbered",
			manifest: `
f bus/iio/devices/iio:device3/name sim
f bus/iio/devices/iio:device3/in_temp_raw 3
f bus/iio/devices/iio:device12/name sim
f bus/iio/devices/iio:device12/in_temp_raw 12
`,
			want: []string{"virtual/sim/1/temp", "virtual/sim/2/temp"},
		},
		{
			name: "device registered directly under /sys/devices is virtual",
			manifest: `
l bus/iio/devices/iio:device0 ../../../devices/iio:device0
f devices/iio:device0/name top
f devices/iio:device0/in_temp_raw 1
`,
			want: []string{"virtual/top/temp"},
		},
		{
			name: "other bus entries are ignored",
			manifest: `
l bus/iio/devices/trigger0 ../../../devices/iio_sysfs_trigger/trigger0
f devices/iio_sysfs_trigger/trigger0/name sysfstrig0
f devices/iio_sysfs_trigger/trigger0/in_temp_raw 1
f bus/iio/devices/iio:device0/name sim
f bus/iio/devices/iio:device0/in_temp_raw 1
`,
			want: []string{"virtual/sim/temp"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chs := iioDiscover(t, sysfstest.Materialize(t, tt.manifest))
			var ids []string
			for _, c := range chs {
				ids = append(ids, c.ID)
			}
			assert.Equal(t, tt.want, ids)
			for _, id := range ids {
				assert.NotContains(t, id, "iio:device")
			}
		})
	}
}

func TestIIODiscoverErrors(t *testing.T) {
	t.Run("no iio bus", func(t *testing.T) {
		chs, err := Discover(t.TempDir(), false, true)
		require.NoError(t, err)
		assert.Empty(t, chs)
	})
	t.Run("bus is not a directory", func(t *testing.T) {
		root := sysfstest.Materialize(t, "f bus/iio/devices x\n")
		_, err := Discover(root, false, true)
		assert.Error(t, err)
	})
	t.Run("link to a file", func(t *testing.T) {
		root := sysfstest.Materialize(t, "f devices/platform/x 1\nl bus/iio/devices/iio:device0 ../../../devices/platform/x\n")
		chs, err := Discover(root, false, true)
		assert.ErrorContains(t, err, "iio:device0")
		assert.Empty(t, chs)
	})
	t.Run("dangling link", func(t *testing.T) {
		root := sysfstest.Materialize(t, `
d devices
l bus/iio/devices/iio:device0 ../../../devices/gone/iio:device0
f bus/iio/devices/iio:device1/name ok
f bus/iio/devices/iio:device1/in_temp_raw 1
`)
		chs, err := Discover(root, false, true)
		assert.ErrorContains(t, err, "iio:device0")
		assert.Equal(t, []string{"temp"}, iioKeys(chs))
	})
	t.Run("link outside devices", func(t *testing.T) {
		outside := sysfstest.Materialize(t, "f iio:device0/in_temp_raw 1\n")
		root := sysfstest.Materialize(t, "d devices\n")
		require.NoError(t, os.MkdirAll(filepath.Join(root, "bus/iio/devices"), 0o755))
		require.NoError(t, os.Symlink(filepath.Join(outside, "iio:device0"), filepath.Join(root, "bus/iio/devices/iio:device0")))
		chs, err := Discover(root, false, true)
		assert.ErrorContains(t, err, "outside")
		assert.Empty(t, chs)
	})
	t.Run("link with no devices directory", func(t *testing.T) {
		outside := sysfstest.Materialize(t, "f iio:device0/in_temp_raw 1\n")
		root := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(root, "bus/iio/devices"), 0o755))
		require.NoError(t, os.Symlink(filepath.Join(outside, "iio:device0"), filepath.Join(root, "bus/iio/devices/iio:device0")))
		chs, err := Discover(root, false, true)
		assert.Error(t, err)
		assert.Empty(t, chs)
	})
}

func TestDiscoverSubsystemSelection(t *testing.T) {
	root := laptopRoot(t)
	b, err := os.ReadFile("../../testdata/sysfs/iio-misc.txt")
	require.NoError(t, err)
	require.NoError(t, sysfstest.Build(root, strings.NewReader(string(b))))

	both, err := Discover(root, true, true)
	require.NoError(t, err)
	hw, err := Discover(root, true, false)
	require.NoError(t, err)
	ii, err := Discover(root, false, true)
	require.NoError(t, err)
	none, err := Discover(root, false, false)
	require.NoError(t, err)

	assert.Empty(t, none)
	assert.NotEmpty(t, hw)
	assert.NotEmpty(t, ii)
	assert.Len(t, both, len(hw)+len(ii))
	subs := map[Subsystem]int{}
	for _, c := range both {
		subs[c.Subsystem]++
	}
	assert.Equal(t, map[Subsystem]int{Hwmon: len(hw), IIO: len(ii)}, subs)
}
