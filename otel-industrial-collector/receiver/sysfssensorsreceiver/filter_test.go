package sysfssensorsreceiver

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sysfs"
)

var (
	coreTemp = sysfs.Channel{Subsystem: sysfs.Hwmon, DeviceName: "coretemp", ID: "platform/coretemp.0/temp1", Key: "temp1", Type: "temp"}
	ucsiCurr = sysfs.Channel{Subsystem: sysfs.Hwmon, DeviceName: "ucsi_source_psy_USBC000:001", ID: "platform/USBC000:00/curr1", Key: "curr1", Type: "curr"}
	htsHum   = sysfs.Channel{Subsystem: sysfs.IIO, DeviceName: "hts221", ID: "i2c-1/1-005f/humidityrelative", Key: "humidityrelative", Type: "humidityrelative"}
	htsTemp  = sysfs.Channel{Subsystem: sysfs.IIO, DeviceName: "hts221", ID: "i2c-1/1-005f/temp", Key: "temp", Type: "temp"}
)

func TestFilterMatches(t *testing.T) {
	tests := []struct {
		name string
		f    Filter
		c    sysfs.Channel
		want bool
	}{
		{"empty filter matches everything", Filter{}, htsHum, true},
		{"subsystem", Filter{Subsystem: "iio"}, htsHum, true},
		{"other subsystem", Filter{Subsystem: "hwmon"}, htsHum, false},
		{"device name glob", Filter{Device: "hts*"}, htsHum, true},
		{"device name glob misses", Filter{Device: "lps*"}, htsHum, false},
		{"device name with colon", Filter{Device: "ucsi_*"}, ucsiCurr, true},
		{"device part of hw.id", Filter{Device: "platform/coretemp.*"}, coreTemp, true},
		{"full hw.id", Filter{Device: "platform/coretemp.0/temp1"}, coreTemp, true},
		{"glob does not cross a slash", Filter{Device: "platform*"}, coreTemp, false},
		{"type glob", Filter{Type: "humidity*"}, htsHum, true},
		{"type glob misses", Filter{Type: "humidity*"}, htsTemp, false},
		{"all fields must match", Filter{Subsystem: "iio", Device: "hts221", Type: "temp"}, htsTemp, true},
		{"one field off", Filter{Subsystem: "iio", Device: "hts221", Type: "pressure"}, htsTemp, false},
		{"malformed pattern matches nothing", Filter{Device: "["}, htsTemp, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.f.matches(tt.c))
		})
	}
}

func TestSelected(t *testing.T) {
	all := []sysfs.Channel{coreTemp, ucsiCurr, htsHum, htsTemp}
	tests := []struct {
		name             string
		include, exclude []Filter
		want             []sysfs.Channel
	}{
		{"no filters keeps everything", nil, nil, all},
		{"include limits", []Filter{{Subsystem: "iio"}}, nil, []sysfs.Channel{htsHum, htsTemp}},
		{"any include matches", []Filter{{Device: "coretemp"}, {Type: "humidity*"}}, nil, []sysfs.Channel{coreTemp, htsHum}},
		{"exclude removes", nil, []Filter{{Subsystem: "hwmon", Device: "ucsi_*"}}, []sysfs.Channel{coreTemp, htsHum, htsTemp}},
		{"exclude wins over include", []Filter{{Subsystem: "iio"}}, []Filter{{Type: "temp"}}, []sysfs.Channel{htsHum}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &Config{Include: tt.include, Exclude: tt.exclude}
			var got []sysfs.Channel
			for _, c := range all {
				if cfg.selected(c) {
					got = append(got, c)
				}
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRuleFor(t *testing.T) {
	cfg := &Config{Devices: []DeviceRule{
		{Match: Filter{Device: "hts221", Type: "temp"}, SampleRate: 1},
		{Match: Filter{Device: "hts*"}, SampleRate: 2},
		{Match: Filter{Device: "hts221"}, SampleRate: 3},
	}}
	r := cfg.ruleFor(htsTemp)
	require.NotNil(t, r)
	assert.Equal(t, 1.0, r.SampleRate, "first match wins")

	r = cfg.ruleFor(htsHum)
	require.NotNil(t, r)
	assert.Equal(t, 2.0, r.SampleRate)

	assert.Nil(t, cfg.ruleFor(coreTemp))
	assert.Nil(t, (&Config{}).ruleFor(htsTemp))
}
