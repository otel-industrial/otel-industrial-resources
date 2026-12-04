package sysfs

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sysfs/sysfstest"
)

// laptopRoot builds the hwmon tree captured from a Dell laptop by
// testdata/mkfake.sh.
func laptopRoot(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../testdata/sysfs/hwmon-laptop.txt")
	require.NoError(t, err)
	return sysfstest.Materialize(t, string(b))
}

// pair is a Limit or an Alarm with the file reduced to its base name.
type pair struct{ Kind, File string }

// summary is a Channel with paths reduced to base names, for table tests.
type summary struct {
	Key, Type, Index, Attribute, Label, ValueFile string
	Scale                                         float64
	Cumulative                                    bool
	Limits, Alarms                                []pair
}

func summarize(c Channel) summary {
	s := summary{
		Key: c.Key, Type: c.Type, Index: c.Index, Attribute: c.Attribute,
		Label: c.Label, Scale: c.Scale, Cumulative: c.Cumulative,
	}
	if c.ValueFile != "" {
		s.ValueFile = filepath.Base(c.ValueFile)
	}
	for _, l := range c.Limits {
		s.Limits = append(s.Limits, pair{l.Kind, filepath.Base(l.File)})
	}
	for _, a := range c.Alarms {
		s.Alarms = append(s.Alarms, pair{a.Kind, filepath.Base(a.File)})
	}
	return s
}

func find(t *testing.T, chs []Channel, device, key string) Channel {
	t.Helper()
	for _, c := range chs {
		if c.DeviceName == device && c.Key == key {
			return c
		}
	}
	require.Failf(t, "channel not found", "%s %s", device, key)
	return Channel{}
}

func temps(idx ...int) []string {
	var out []string
	for _, i := range idx {
		out = append(out, "temp"+strconv.Itoa(i))
	}
	return out
}

func TestDiscoverLaptop(t *testing.T) {
	root := laptopRoot(t)
	chs, err := Discover(root, true, false)
	require.NoError(t, err)

	wmi := "platform/PNP0C14:0"
	devices := []struct {
		name, class, id string
		keys            []string
	}{
		{"BAT0", "hwmon1", "LNXSYSTM:00/LNXSYBUS:00/PNP0C0A:00/power_supply/BAT0", []string{"in0", "temp1", "curr1"}},
		{"nvme", "hwmon2", "pci0000:00/0000:00:06.0/0000:01:00.0/nvme/nvme0", temps(1, 2, 3)},
		{"dell_smm", "hwmon6", wmi + "6/wmi_bus/wmi_bus-PNP0C14:06/F1DDEE52-063C-4784-A11E-8A06684B9B01",
			append([]string{"fan1", "fan1_target", "fan2", "fan2_target", "pwm1", "pwm2"}, temps(1, 2, 3, 4, 5, 6, 7, 8, 9)...)},
		{"dell_ddv", "hwmon5", wmi + "7/wmi_bus/wmi_bus-PNP0C14:07/8A42EA14-4F2A-FD45-6422-0087F7A7E608",
			append([]string{"fan1", "fan2"}, temps(1, 2, 3, 4, 5, 6, 7, 8, 9)...)},
		{"ucsi_source_psy_USBC000:001", "hwmon3", "platform/USBC000:00/power_supply/ucsi-source-psy-USBC000:001", []string{"in0", "curr1"}},
		{"ucsi_source_psy_USBC000:002", "hwmon4", "platform/USBC000:00/power_supply/ucsi-source-psy-USBC000:002", []string{"in0", "curr1"}},
		{"coretemp", "hwmon7", "platform/coretemp.0", temps(1, 2, 6, 10, 11, 12, 13, 14, 15, 16, 17, 18, 22, 26, 30, 34, 35)},
		{"iwlwifi_1", "hwmon8", "virtual/thermal/thermal_zone8", temps(1)},
	}

	var wantOrder []string
	for _, d := range devices {
		for _, k := range d.keys {
			wantOrder = append(wantOrder, d.name+" "+k)
		}
	}
	var gotOrder []string
	for _, c := range chs {
		gotOrder = append(gotOrder, c.DeviceName+" "+c.Key)
	}
	assert.Equal(t, wantOrder, gotOrder, "AC has no channels; devices sorted by ID, channels by type and index")

	for _, d := range devices {
		for _, k := range d.keys {
			c := find(t, chs, d.name, k)
			assert.Equal(t, Hwmon, c.Subsystem)
			assert.Equal(t, filepath.Join(root, "class/hwmon", d.class), c.DeviceDir)
			assert.Equal(t, d.id+"/"+k, c.ID)
			assert.Zero(t, c.Offset)
			_, err := c.Read()
			assert.NoError(t, err, c.ID)
		}
	}

	for _, tc := range []struct {
		device string
		want   summary
		value  float64
	}{
		{"BAT0", summary{Key: "curr1", Type: "curr", Index: "1", Attribute: "input", ValueFile: "curr1_input", Scale: 1e-3}, 3.997},
		{"BAT0", summary{Key: "in0", Type: "in", Index: "0", Attribute: "input", ValueFile: "in0_input", Scale: 1e-3}, 12.695},
		{"BAT0", summary{Key: "temp1", Type: "temp", Index: "1", Attribute: "input", Label: "temp", ValueFile: "temp1_input", Scale: 1e-3}, 30.1},
		{"nvme", summary{
			Key: "temp1", Type: "temp", Index: "1", Attribute: "input", Label: "Composite", ValueFile: "temp1_input", Scale: 1e-3,
			Limits: []pair{{"low.degraded", "temp1_min"}, {"high.degraded", "temp1_max"}, {"high.critical", "temp1_crit"}},
			Alarms: []pair{{"alarm", "temp1_alarm"}},
		}, 35.85},
		{"nvme", summary{
			Key: "temp2", Type: "temp", Index: "2", Attribute: "input", Label: "Sensor 1", ValueFile: "temp2_input", Scale: 1e-3,
			Limits: []pair{{"low.degraded", "temp2_min"}, {"high.degraded", "temp2_max"}},
		}, 30.85},
		{"coretemp", summary{
			Key: "temp1", Type: "temp", Index: "1", Attribute: "input", Label: "Package id 0", ValueFile: "temp1_input", Scale: 1e-3,
			Limits: []pair{{"high.degraded", "temp1_max"}, {"high.critical", "temp1_crit"}},
			Alarms: []pair{{"crit_alarm", "temp1_crit_alarm"}},
		}, 38},
		{"dell_smm", summary{
			Key: "fan1", Type: "fan", Index: "1", Attribute: "input", ValueFile: "fan1_input", Scale: 1,
			Limits: []pair{{"low.degraded", "fan1_min"}, {"max", "fan1_max"}},
		}, 1437},
		{"dell_smm", summary{Key: "fan1_target", Type: "fan", Index: "1", Attribute: "target", ValueFile: "fan1_target", Scale: 1}, 2400},
		{"dell_smm", summary{Key: "pwm2", Type: "pwm", Index: "2", ValueFile: "pwm2", Scale: 1.0 / 255}, 128.0 / 255},
		{"dell_smm", summary{Key: "temp4", Type: "temp", Index: "4", Attribute: "input", ValueFile: "temp4_input", Scale: 1e-3}, 44},
		{"dell_ddv", summary{Key: "fan2", Type: "fan", Index: "2", Attribute: "input", Label: "Video Fan", ValueFile: "fan2_input", Scale: 1}, 1424},
		{"ucsi_source_psy_USBC000:002", summary{
			Key: "in0", Type: "in", Index: "0", Attribute: "input", ValueFile: "in0_input", Scale: 1e-3,
			Limits: []pair{{"low.degraded", "in0_min"}, {"high.degraded", "in0_max"}},
		}, 20},
		{"ucsi_source_psy_USBC000:002", summary{
			Key: "curr1", Type: "curr", Index: "1", Attribute: "input", ValueFile: "curr1_input", Scale: 1e-3,
			Limits: []pair{{"high.degraded", "curr1_max"}},
		}, 6.5},
		{"iwlwifi_1", summary{Key: "temp1", Type: "temp", Index: "1", Attribute: "input", ValueFile: "temp1_input", Scale: 1e-3}, 41},
	} {
		t.Run(tc.device+"/"+tc.want.Key, func(t *testing.T) {
			c := find(t, chs, tc.device, tc.want.Key)
			assert.Equal(t, tc.want, summarize(c))
			v, err := c.Read()
			require.NoError(t, err)
			assert.InDelta(t, tc.value, v, 1e-9)
		})
	}

	nvme := find(t, chs, "nvme", "temp1")
	for i, want := range []float64{-0.15, 82.85, 84.85} {
		v, err := nvme.ReadLimit(nvme.Limits[i])
		require.NoError(t, err)
		assert.InDelta(t, want, v, 1e-9, nvme.Limits[i].File)
	}
	on, err := ReadAlarm(nvme.Alarms[0])
	require.NoError(t, err)
	assert.False(t, on)

	fan := find(t, chs, "dell_smm", "fan1")
	v, err := fan.ReadLimit(fan.Limits[1])
	require.NoError(t, err)
	assert.InDelta(t, 4200.0, v, 1e-9)
}

// allTypes has every hwmon type, including ones the laptop lacks.
const allTypes = `
l class/hwmon/hwmon0 ../../devices/platform/fake.0/hwmon/hwmon0
l devices/platform/fake.0/hwmon/hwmon0/device ../../../fake.0
f devices/platform/fake.0/hwmon/hwmon0/name fake
f devices/platform/fake.0/hwmon/hwmon0/update_interval 1000
f devices/platform/fake.0/hwmon/hwmon0/foo1_input 5
f devices/platform/fake.0/hwmon/hwmon0/in0_input 1234
f devices/platform/fake.0/hwmon/hwmon0/in0_label VCore
f devices/platform/fake.0/hwmon/hwmon0/in0_min 1000
f devices/platform/fake.0/hwmon/hwmon0/in0_max 1500
f devices/platform/fake.0/hwmon/hwmon0/in0_lcrit 900
f devices/platform/fake.0/hwmon/hwmon0/in0_crit 1600
f devices/platform/fake.0/hwmon/hwmon0/in0_emergency 1700
f devices/platform/fake.0/hwmon/hwmon0/in0_lemergency 800
f devices/platform/fake.0/hwmon/hwmon0/in0_alarm 0
f devices/platform/fake.0/hwmon/hwmon0/in0_min_alarm 0
f devices/platform/fake.0/hwmon/hwmon0/in0_max_alarm 1
f devices/platform/fake.0/hwmon/hwmon0/in0_lcrit_alarm 0
f devices/platform/fake.0/hwmon/hwmon0/in0_crit_alarm 0
f devices/platform/fake.0/hwmon/hwmon0/in0_emergency_alarm 0
f devices/platform/fake.0/hwmon/hwmon0/in0_beep 1
f devices/platform/fake.0/hwmon/hwmon0/cpu0_vid 1100
f devices/platform/fake.0/hwmon/hwmon0/cpu1_vid garbage
f devices/platform/fake.0/hwmon/hwmon0/fan1_input 1500
f devices/platform/fake.0/hwmon/hwmon0/fan1_min 500
f devices/platform/fake.0/hwmon/hwmon0/fan1_max 5000
f devices/platform/fake.0/hwmon/hwmon0/fan1_target 2000
f devices/platform/fake.0/hwmon/hwmon0/fan1_alarm 0
f devices/platform/fake.0/hwmon/hwmon0/fan1_fault 0
f devices/platform/fake.0/hwmon/hwmon0/fan1_div 2
f devices/platform/fake.0/hwmon/hwmon0/fan2_target 1000
f devices/platform/fake.0/hwmon/hwmon0/fan3_target x
f devices/platform/fake.0/hwmon/hwmon0/pwm1 51
f devices/platform/fake.0/hwmon/hwmon0/pwm1_enable 2
f devices/platform/fake.0/hwmon/hwmon0/pwm2 x
f devices/platform/fake.0/hwmon/hwmon0/temp1_input 45500
f devices/platform/fake.0/hwmon/hwmon0/temp1_max 80000
f devices/platform/fake.0/hwmon/hwmon0/temp1_crit 95000
f devices/platform/fake.0/hwmon/hwmon0/temp1_emergency 105000
f devices/platform/fake.0/hwmon/hwmon0/temp1_crit_hyst 90000
f devices/platform/fake.0/hwmon/hwmon0/temp1_lowest 20000
f devices/platform/fake.0/hwmon/hwmon0/temp1_fault 0
f devices/platform/fake.0/hwmon/hwmon0/temp2_fault 1
d devices/platform/fake.0/hwmon/hwmon0/temp3_input
f devices/platform/fake.0/hwmon/hwmon0/temp4_input garbage
f devices/platform/fake.0/hwmon/hwmon0/temp4_max 1
f devices/platform/fake.0/hwmon/hwmon0/temp5_label lonely
f devices/platform/fake.0/hwmon/hwmon0/curr1_input 250
f devices/platform/fake.0/hwmon/hwmon0/curr1_lcrit 0
f devices/platform/fake.0/hwmon/hwmon0/curr1_crit 3000
f devices/platform/fake.0/hwmon/hwmon0/power1_input 15000000
f devices/platform/fake.0/hwmon/hwmon0/power1_average 14000000
f devices/platform/fake.0/hwmon/hwmon0/power1_min 0
f devices/platform/fake.0/hwmon/hwmon0/power1_max 20000000
f devices/platform/fake.0/hwmon/hwmon0/power1_crit 25000000
f devices/platform/fake.0/hwmon/hwmon0/power1_cap 18000000
f devices/platform/fake.0/hwmon/hwmon0/power1_cap_alarm 0
f devices/platform/fake.0/hwmon/hwmon0/power2_average 7500000
f devices/platform/fake.0/hwmon/hwmon0/power2_max 10000000
f devices/platform/fake.0/hwmon/hwmon0/power3_crit 1
f devices/platform/fake.0/hwmon/hwmon0/energy1_input 3600000000
f devices/platform/fake.0/hwmon/hwmon0/energy1_max 1
f devices/platform/fake.0/hwmon/hwmon0/humidity1_input 45000
f devices/platform/fake.0/hwmon/hwmon0/humidity1_min 20000
f devices/platform/fake.0/hwmon/hwmon0/humidity1_max 80000
f devices/platform/fake.0/hwmon/hwmon0/intrusion0_alarm 1
f devices/platform/fake.0/hwmon/hwmon0/intrusion0_beep 0
f devices/platform/fake.0/hwmon/hwmon0/intrusion1_beep 0
`

func TestDiscoverAllTypes(t *testing.T) {
	root := sysfstest.Materialize(t, allTypes)
	chs, err := Discover(root, true, false)
	require.NoError(t, err)

	type row struct {
		want  summary
		value float64
	}
	rows := []row{
		{summary{
			Key: "in0", Type: "in", Index: "0", Attribute: "input", Label: "VCore", ValueFile: "in0_input", Scale: 1e-3,
			Limits: []pair{{"low.degraded", "in0_min"}, {"high.degraded", "in0_max"}, {"low.critical", "in0_lcrit"}, {"high.critical", "in0_crit"}},
			Alarms: []pair{{"alarm", "in0_alarm"}, {"min_alarm", "in0_min_alarm"}, {"max_alarm", "in0_max_alarm"}, {"lcrit_alarm", "in0_lcrit_alarm"}, {"crit_alarm", "in0_crit_alarm"}},
		}, 1.234},
		{summary{Key: "cpu0_vid", Type: "cpu", Index: "0", Attribute: "vid", ValueFile: "cpu0_vid", Scale: 1e-3}, 1.1},
		{summary{
			Key: "fan1", Type: "fan", Index: "1", Attribute: "input", ValueFile: "fan1_input", Scale: 1,
			Limits: []pair{{"low.degraded", "fan1_min"}, {"max", "fan1_max"}},
			Alarms: []pair{{"alarm", "fan1_alarm"}, {"fault", "fan1_fault"}},
		}, 1500},
		{summary{Key: "fan1_target", Type: "fan", Index: "1", Attribute: "target", ValueFile: "fan1_target", Scale: 1}, 2000},
		{summary{Key: "fan2_target", Type: "fan", Index: "2", Attribute: "target", ValueFile: "fan2_target", Scale: 1}, 1000},
		{summary{Key: "pwm1", Type: "pwm", Index: "1", ValueFile: "pwm1", Scale: 1.0 / 255}, 0.2},
		{summary{
			Key: "temp1", Type: "temp", Index: "1", Attribute: "input", ValueFile: "temp1_input", Scale: 1e-3,
			Limits: []pair{{"high.degraded", "temp1_max"}, {"high.critical", "temp1_crit"}},
			Alarms: []pair{{"fault", "temp1_fault"}},
		}, 45.5},
		{summary{
			Key: "temp2", Type: "temp", Index: "2", Attribute: "input", ValueFile: "temp2_input", Scale: 1e-3,
			Alarms: []pair{{"fault", "temp2_fault"}},
		}, 0},
		{summary{
			Key: "curr1", Type: "curr", Index: "1", Attribute: "input", ValueFile: "curr1_input", Scale: 1e-3,
			Limits: []pair{{"low.critical", "curr1_lcrit"}, {"high.critical", "curr1_crit"}},
		}, 0.25},
		{summary{
			Key: "power1", Type: "power", Index: "1", Attribute: "input", ValueFile: "power1_input", Scale: 1e-6,
			Limits: []pair{{"high.degraded", "power1_max"}, {"high.critical", "power1_crit"}, {"max", "power1_cap"}},
		}, 15},
		{summary{
			Key: "power2", Type: "power", Index: "2", Attribute: "average", ValueFile: "power2_average", Scale: 1e-6,
			Limits: []pair{{"high.degraded", "power2_max"}},
		}, 7.5},
		{summary{Key: "energy1", Type: "energy", Index: "1", Attribute: "input", ValueFile: "energy1_input", Scale: 1e-6, Cumulative: true}, 3600},
		{summary{
			Key: "humidity1", Type: "humidity", Index: "1", Attribute: "input", ValueFile: "humidity1_input", Scale: 1e-5,
			Limits: []pair{{"low.degraded", "humidity1_min"}, {"high.degraded", "humidity1_max"}},
		}, 0.45},
		{summary{
			Key: "intrusion0", Type: "intrusion", Index: "0", Scale: 1,
			Alarms: []pair{{"alarm", "intrusion0_alarm"}},
		}, 0},
	}

	var got []summary
	for _, c := range chs {
		got = append(got, summarize(c))
	}
	var want []summary
	for _, r := range rows {
		want = append(want, r.want)
	}
	require.Equal(t, want, got)

	for i, r := range rows {
		c := chs[i]
		assert.Equal(t, "platform/fake.0/"+c.Key, c.ID)
		assert.Equal(t, "fake", c.DeviceName)
		v, err := c.Read()
		switch c.Key {
		case "temp2":
			require.ErrorIs(t, err, fs.ErrNotExist, "fault-only channel is kept, its value is missing")
		case "intrusion0":
			require.ErrorContains(t, err, "platform/fake.0/intrusion0 has no value file")
		default:
			require.NoError(t, err, c.Key)
			assert.InDelta(t, r.value, v, 1e-9, c.Key)
		}
	}

	hum := chs[12]
	v, err := hum.ReadLimit(hum.Limits[1])
	require.NoError(t, err)
	assert.InDelta(t, 0.8, v, 1e-9)

	on, err := ReadAlarm(chs[7].Alarms[0])
	require.NoError(t, err)
	assert.True(t, on, "temp2_fault is 1")
	on, err = ReadAlarm(chs[13].Alarms[0])
	require.NoError(t, err)
	assert.True(t, on, "intrusion0_alarm is 1")
	on, err = ReadAlarm(chs[0].Alarms[0])
	require.NoError(t, err)
	assert.False(t, on, "in0_alarm is 0")
}

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
	return p
}

func TestReadErrors(t *testing.T) {
	dir := t.TempDir()

	missing := filepath.Join(dir, "temp1_input")
	_, err := Channel{ValueFile: missing, Scale: 1}.Read()
	require.ErrorIs(t, err, fs.ErrNotExist)
	assert.Contains(t, err.Error(), missing)

	// A directory stands in for EAGAIN and ENODATA, which a regular file
	// can't produce. It takes the same error path.
	_, err = Channel{ValueFile: dir, Scale: 1}.Read()
	require.ErrorIs(t, err, syscall.EISDIR, "the errno of a failed read is kept")
	assert.Contains(t, err.Error(), dir)

	bad := writeFile(t, dir, "in0_input", "N/A\n")
	_, err = Channel{ValueFile: bad, Scale: 1}.Read()
	require.ErrorIs(t, err, strconv.ErrSyntax)
	assert.Contains(t, err.Error(), bad)

	_, err = Channel{ID: "x/intrusion0"}.Read()
	require.ErrorContains(t, err, "x/intrusion0 has no value file")

	_, err = Channel{Scale: 1}.ReadLimit(Limit{Kind: "max", File: missing})
	require.ErrorIs(t, err, fs.ErrNotExist)

	_, err = ReadAlarm(Alarm{Kind: "alarm", File: bad})
	require.ErrorIs(t, err, strconv.ErrSyntax)
}

func TestReadOffsetThenScale(t *testing.T) {
	raw := writeFile(t, t.TempDir(), "in_voltage0_raw", " 100\n")
	v, err := Channel{ValueFile: raw, Offset: 5, Scale: 0.5}.Read()
	require.NoError(t, err)
	assert.InDelta(t, 52.5, v, 1e-12)
}

// oneDevice is a device under a PCI path with its class link named hwmonN.
func oneDevice(n string) string {
	d := "devices/pci0000:00/0000:00:1f.3/hwmon/" + n
	return strings.Join([]string{
		"l class/hwmon/" + n + " ../../" + d,
		"l " + d + "/device ../../../0000:00:1f.3",
		"f " + d + "/name chip",
		"f " + d + "/temp1_input 1000",
	}, "\n")
}

func TestIDSurvivesRenumbering(t *testing.T) {
	a, err := Discover(sysfstest.Materialize(t, oneDevice("hwmon3")), true, false)
	require.NoError(t, err)
	b, err := Discover(sysfstest.Materialize(t, oneDevice("hwmon11")), true, false)
	require.NoError(t, err)
	require.Len(t, a, 1)
	require.Len(t, b, 1)
	assert.Equal(t, "pci0000:00/0000:00:1f.3/temp1", a[0].ID)
	assert.Equal(t, a[0].ID, b[0].ID)
	assert.NotEqual(t, a[0].DeviceDir, b[0].DeviceDir)
}

// virtualDevice is a hwmon device with no device link.
func virtualDevice(n, name, value string) string {
	d := "devices/virtual/hwmon/" + n
	return strings.Join([]string{
		"l class/hwmon/" + n + " ../../" + d,
		"f " + d + "/name " + name,
		"f " + d + "/temp1_input " + value,
	}, "\n")
}

func TestVirtualDeviceIDs(t *testing.T) {
	ids := func(t *testing.T, manifest string) map[string]float64 {
		chs, err := Discover(sysfstest.Materialize(t, manifest), true, false)
		require.NoError(t, err)
		out := map[string]float64{}
		for _, c := range chs {
			v, err := c.Read()
			require.NoError(t, err)
			out[c.ID] = v
		}
		return out
	}

	want := map[string]float64{
		"virtual/bar/temp1":   3,
		"virtual/foo/1/temp1": 1, // hwmon2 sorts before hwmon10
		"virtual/foo/2/temp1": 2,
	}
	assert.Equal(t, want, ids(t, strings.Join([]string{
		virtualDevice("hwmon10", "foo", "2000"),
		virtualDevice("hwmon2", "foo", "1000"),
		virtualDevice("hwmon3", "bar", "3000"),
	}, "\n")))

	// Renumbering keeps the IDs while the set of virtual devices and the
	// order of their numbers stay the same.
	assert.Equal(t, want, ids(t, strings.Join([]string{
		virtualDevice("hwmon12", "foo", "2000"),
		virtualDevice("hwmon4", "foo", "1000"),
		virtualDevice("hwmon9", "bar", "3000"),
	}, "\n")))
}

// sharedParentDevice is a hwmon device whose device link resolves to the one
// PCI device shared by every caller.
func sharedParentDevice(n, name, value string) string {
	d := "devices/pci0000:00/0000:00:1f.3/hwmon/" + n
	return strings.Join([]string{
		"l class/hwmon/" + n + " ../../" + d,
		"l " + d + "/device ../../../0000:00:1f.3",
		"f " + d + "/name " + name,
		"f " + d + "/temp1_input " + value,
	}, "\n")
}

func idValues(t *testing.T, manifest string) map[string]float64 {
	t.Helper()
	chs, err := Discover(sysfstest.Materialize(t, manifest), true, false)
	require.NoError(t, err)
	out := map[string]float64{}
	for _, c := range chs {
		v, err := c.Read()
		require.NoError(t, err)
		require.NotContains(t, c.ID, "hwmon", "hwmonN must not appear in an ID")
		out[c.ID] = v
	}
	return out
}

func TestSharedParentDeviceIDs(t *testing.T) {
	// Different names get the name as a suffix.
	assert.Equal(t, map[string]float64{
		"pci0000:00/0000:00:1f.3/chipa/temp1": 1,
		"pci0000:00/0000:00:1f.3/chipb/temp1": 2,
	}, idValues(t, strings.Join([]string{
		sharedParentDevice("hwmon5", "chipb", "2000"),
		sharedParentDevice("hwmon1", "chipa", "1000"),
	}, "\n")))

	// Equal names also get a number, in the numeric order of hwmonN. Renumbering
	// keeps the IDs while that order stays the same.
	want := map[string]float64{
		"pci0000:00/0000:00:1f.3/chip/1/temp1": 1,
		"pci0000:00/0000:00:1f.3/chip/2/temp1": 2,
		"pci0000:00/0000:00:1f.3/other/temp1":  3,
	}
	assert.Equal(t, want, idValues(t, strings.Join([]string{
		sharedParentDevice("hwmon10", "chip", "2000"),
		sharedParentDevice("hwmon2", "chip", "1000"),
		sharedParentDevice("hwmon3", "other", "3000"),
	}, "\n")))
	assert.Equal(t, want, idValues(t, strings.Join([]string{
		sharedParentDevice("hwmon12", "chip", "2000"),
		sharedParentDevice("hwmon4", "chip", "1000"),
		sharedParentDevice("hwmon9", "other", "3000"),
	}, "\n")))

	// A device alone on its parent keeps the plain ID.
	assert.Equal(t, map[string]float64{
		"pci0000:00/0000:00:1f.3/temp1": 1,
	}, idValues(t, sharedParentDevice("hwmon1", "chip", "1000")))
}

func TestUnnamedDevices(t *testing.T) {
	assert.Equal(t, map[string]float64{
		"virtual/unnamed/temp1": 1,
	}, idValues(t, virtualDevice("hwmon1", "", "1000")))

	assert.Equal(t, map[string]float64{
		"pci0000:00/0000:00:1f.3/unnamed/1/temp1": 1,
		"pci0000:00/0000:00:1f.3/unnamed/2/temp1": 2,
	}, idValues(t, strings.Join([]string{
		sharedParentDevice("hwmon1", "", "1000"),
		sharedParentDevice("hwmon2", "", "2000"),
	}, "\n")))
}

func TestDiscoverSkipsBrokenDevices(t *testing.T) {
	manifest := strings.Join([]string{
		oneDevice("hwmon0"),
		// No name file: DeviceName is empty.
		"l class/hwmon/hwmon1 ../../devices/platform/noname.0/hwmon/hwmon1",
		"l devices/platform/noname.0/hwmon/hwmon1/device ../../../noname.0",
		"f devices/platform/noname.0/hwmon/hwmon1/in0_input 5000",
		// Class link to nothing.
		"l class/hwmon/hwmon5 ../../devices/platform/gone.0/hwmon/hwmon5",
		// Device link outside <root>/devices.
		"l class/hwmon/hwmon6 ../../devices/platform/out.0/hwmon/hwmon6",
		"l devices/platform/out.0/hwmon/hwmon6/device ../../../../../outside",
		"d outside",
		"f devices/platform/out.0/hwmon/hwmon6/temp1_input 1000",
		// Dangling device link.
		"l class/hwmon/hwmon7 ../../devices/platform/dangle.0/hwmon/hwmon7",
		"l devices/platform/dangle.0/hwmon/hwmon7/device ../../../missing.0",
		"f devices/platform/dangle.0/hwmon/hwmon7/temp1_input 1000",
	}, "\n")
	root := sysfstest.Materialize(t, manifest)
	chs, err := Discover(root, true, false)
	require.Error(t, err)
	for _, n := range []string{"hwmon5", "hwmon6", "hwmon7"} {
		assert.Contains(t, err.Error(), filepath.Join(root, "class/hwmon", n))
	}
	assert.Contains(t, err.Error(), "outside")

	require.Len(t, chs, 2, "good devices are still listed")
	assert.Equal(t, "pci0000:00/0000:00:1f.3/temp1", chs[0].ID)
	assert.Equal(t, "platform/noname.0/in0", chs[1].ID)
	assert.Empty(t, chs[1].DeviceName)
}

func TestDiscoverNoDevicesDir(t *testing.T) {
	root := sysfstest.Materialize(t, strings.Join([]string{
		"l class/hwmon/hwmon0 ../../elsewhere/hwmon0",
		"l elsewhere/hwmon0/device ..",
		"f elsewhere/hwmon0/temp1_input 1000",
	}, "\n"))
	chs, err := Discover(root, true, false)
	require.ErrorContains(t, err, filepath.Join(root, "devices"))
	assert.Empty(t, chs)
}

func TestDiscoverEmptyAndDisabled(t *testing.T) {
	chs, err := Discover(t.TempDir(), true, true)
	require.NoError(t, err, "no class/hwmon: nothing to list")
	assert.Empty(t, chs)

	root := laptopRoot(t)
	chs, err = Discover(root, false, false)
	require.NoError(t, err)
	assert.Empty(t, chs, "hwmon disabled")

	chs, err = Discover(root, false, true)
	require.NoError(t, err)
	assert.Empty(t, chs, "IIO is not discovered yet")

	notDir := sysfstest.Materialize(t, "f class/hwmon x")
	_, err = Discover(notDir, true, false)
	require.ErrorIs(t, err, syscall.ENOTDIR)
}

func TestDiscoverRelativeRoot(t *testing.T) {
	root := laptopRoot(t)
	abs, err := Discover(root, true, false)
	require.NoError(t, err)

	t.Chdir(root)
	rel, err := Discover(".", true, false)
	require.NoError(t, err)
	require.Len(t, rel, len(abs))
	for i := range rel {
		assert.True(t, filepath.IsAbs(rel[i].DeviceDir), rel[i].DeviceDir)
		assert.True(t, filepath.IsAbs(rel[i].ValueFile), rel[i].ValueFile)
		assert.Equal(t, abs[i].ID, rel[i].ID)
	}
}

func TestDiscoverNoWorkingDir(t *testing.T) {
	dir := t.TempDir()
	gone := filepath.Join(dir, "gone")
	require.NoError(t, os.Mkdir(gone, 0o755))
	t.Chdir(gone)
	require.NoError(t, os.Remove(gone))
	t.Setenv("PWD", "")
	_, err := Discover("sys", true, false)
	require.Error(t, err)
}
