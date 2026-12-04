package sysfssensorsreceiver

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver/receivertest"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/aggregate"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/metadata"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sysfs"
)

const (
	attrStatistic = "industrial.sensor.statistic"
	attrAxis      = "industrial.sensor.axis"
	attrModifier  = "industrial.sensor.modifier"
	attrLocation  = "hw.sensor_location"
	attrType      = "hw.type"
)

func newTestEmitter() emitter {
	mb := metadata.NewMetricsBuilder(metadata.NewDefaultMetricsBuilderConfig(), receivertest.NewNopSettings(metadata.Type))
	return emitter{mb: mb, ts: pcommon.NewTimestampFromTime(time.Unix(1700000000, 0))}
}

// emitted emits the builder's metrics with units rewritten, by name.
func emitted(e emitter) map[string]pmetric.Metric {
	md := e.mb.Emit()
	rewriteUnits(md)
	return byName(md)
}

func byName(md pmetric.Metrics) map[string]pmetric.Metric {
	out := map[string]pmetric.Metric{}
	for i := 0; i < md.ResourceMetrics().Len(); i++ {
		sms := md.ResourceMetrics().At(i).ScopeMetrics()
		for j := 0; j < sms.Len(); j++ {
			ms := sms.At(j).Metrics()
			for k := 0; k < ms.Len(); k++ {
				out[ms.At(k).Name()] = ms.At(k)
			}
		}
	}
	return out
}

func points(m pmetric.Metric) pmetric.NumberDataPointSlice {
	if m.Type() == pmetric.MetricTypeSum {
		return m.Sum().DataPoints()
	}
	return m.Gauge().DataPoints()
}

func attr(dp pmetric.NumberDataPoint, key string) (string, bool) {
	v, ok := dp.Attributes().Get(key)
	if !ok {
		return "", false
	}
	return v.AsString(), true
}

// pointsBy indexes a metric's points by the value of one attribute.
func pointsBy(t *testing.T, m pmetric.Metric, key string) map[string]pmetric.NumberDataPoint {
	t.Helper()
	out := map[string]pmetric.NumberDataPoint{}
	dps := points(m)
	for i := 0; i < dps.Len(); i++ {
		v, ok := attr(dps.At(i), key)
		require.True(t, ok, "%s point without %s", m.Name(), key)
		out[v] = dps.At(i)
	}
	return out
}

func value(dp pmetric.NumberDataPoint) float64 {
	if dp.ValueType() == pmetric.NumberDataPointValueTypeInt {
		return float64(dp.IntValue())
	}
	return dp.DoubleValue()
}

var oneSample = aggregate.Stats{Count: 1, Min: 1, Max: 1, Mean: 1, RMS: 1}

// TestEveryTypeMapsToItsMetric follows the tables of
// semantic-conventions-industrial/docs/linux-sysfs-sensors.md.
func TestEveryTypeMapsToItsMetric(t *testing.T) {
	const (
		gauge = pmetric.MetricTypeGauge
		sum   = pmetric.MetricTypeSum
	)
	tests := []struct {
		sub      sysfs.Subsystem
		typ      string
		attr     string // hwmon Attribute
		modifier string
		inst     instrument
		metric   string
		unit     string
		mtype    pmetric.MetricType
	}{
		{sysfs.IIO, "voltage", "", "", instStats, "hw.voltage", "V", gauge},
		{sysfs.IIO, "current", "", "", instStats, "industrial.sensor.current", "A", gauge},
		{sysfs.IIO, "power", "", "", instStats, "hw.power", "W", gauge},
		{sysfs.IIO, "accel", "", "", instStats, "industrial.sensor.acceleration", "m/s2", gauge},
		{sysfs.IIO, "anglvel", "", "", instStats, "industrial.sensor.angular_velocity", "rad/s", gauge},
		{sysfs.IIO, "magn", "", "", instStats, "industrial.sensor.magnetic_field", "T", gauge},
		{sysfs.IIO, "illuminance", "", "", instStats, "industrial.sensor.illuminance", "lx", gauge},
		{sysfs.IIO, "intensity", "", "ir", instStats, "industrial.sensor.intensity", "1", gauge},
		{sysfs.IIO, "proximity", "", "", instStats, "industrial.sensor.proximity", "m", gauge},
		{sysfs.IIO, "temp", "", "", instStats, "hw.temperature", "Cel", gauge},
		{sysfs.IIO, "incli", "", "", instStats, "industrial.sensor.inclination", "rad", gauge},
		{sysfs.IIO, "rot", "", "yaw", instStats, "industrial.sensor.rotation", "rad", gauge},
		{sysfs.IIO, "rot", "", "from_north_magnetic", instStats, "industrial.sensor.rotation", "rad", gauge},
		{sysfs.IIO, "rot", "", "quaternion", instStats, "industrial.sensor.rotation.quaternion", "1", gauge},
		{sysfs.IIO, "rot", "", "quaternionaxis", instStats, "industrial.sensor.rotation.quaternion", "1", gauge},
		{sysfs.IIO, "angl", "", "", instStats, "industrial.sensor.angle", "rad", gauge},
		{sysfs.IIO, "capacitance", "", "", instStats, "industrial.sensor.capacitance", "F", gauge},
		{sysfs.IIO, "altvoltage", "", "", instStats, "industrial.sensor.altvoltage", "V", gauge},
		{sysfs.IIO, "cct", "", "", instStats, "industrial.sensor.correlated_color_temperature", "K", gauge},
		{sysfs.IIO, "pressure", "", "", instStats, "industrial.sensor.pressure", "Pa", gauge},
		{sysfs.IIO, "humidityrelative", "", "", instStats, "industrial.sensor.humidity", "1", gauge},
		{sysfs.IIO, "activity", "", "running", instStats, "industrial.sensor.activity", "1", gauge},
		{sysfs.IIO, "steps", "", "", instCumulative, "industrial.sensor.steps", "{step}", sum},
		{sysfs.IIO, "energy", "", "", instCumulative, "hw.energy", "J", sum},
		{sysfs.IIO, "distance", "", "", instStats, "industrial.sensor.distance", "m", gauge},
		{sysfs.IIO, "velocity", "", "", instStats, "industrial.sensor.velocity", "m/s", gauge},
		{sysfs.IIO, "concentration", "", "co2", instStats, "industrial.sensor.concentration", "1", gauge},
		{sysfs.IIO, "resistance", "", "", instStats, "industrial.sensor.resistance", "Ohm", gauge},
		{sysfs.IIO, "ph", "", "", instStats, "industrial.sensor.ph", "[pH]", gauge},
		{sysfs.IIO, "uvindex", "", "", instStats, "industrial.sensor.uv_index", "1", gauge},
		{sysfs.IIO, "electricalconductivity", "", "", instStats, "industrial.sensor.electrical_conductivity", "S/m", gauge},
		{sysfs.IIO, "count", "", "", instCumulative, "industrial.sensor.count", "{count}", sum},
		{sysfs.IIO, "gravity", "", "", instStats, "industrial.sensor.gravity", "m/s2", gauge},
		{sysfs.IIO, "positionrelative", "", "", instStats, "industrial.sensor.position_relative", "1", gauge},
		{sysfs.IIO, "phase", "", "", instStats, "industrial.sensor.phase", "rad", gauge},
		{sysfs.IIO, "massconcentration", "", "pm2p5", instStats, "industrial.sensor.mass_concentration", "g/m3", gauge},
		{sysfs.IIO, "deltaangl", "", "", instStats, "industrial.sensor.delta_angle", "rad", gauge},
		{sysfs.IIO, "deltavelocity", "", "", instStats, "industrial.sensor.delta_velocity", "m/s", gauge},
		{sysfs.IIO, "colortemp", "", "", instStats, "industrial.sensor.color_temperature", "K", gauge},
		{sysfs.IIO, "chromaticity", "", "", instStats, "industrial.sensor.chromaticity", "1", gauge},
		{sysfs.IIO, "attention", "", "", instStats, "industrial.sensor.attention", "1", gauge},
		{sysfs.IIO, "altcurrent", "", "", instStats, "industrial.sensor.altcurrent", "A", gauge},
		{sysfs.IIO, "coverage", "", "", instStats, "industrial.sensor.coverage", "1", gauge},
		{sysfs.IIO, "volumeflow", "", "", instStats, "industrial.sensor.volume_flow", "m3/s", gauge},
		{sysfs.IIO, "frequency", "", "", instStats, "industrial.sensor.frequency", "Hz", gauge},
		{sysfs.Hwmon, "in", "input", "", instStats, "hw.voltage", "V", gauge},
		{sysfs.Hwmon, "cpu", "vid", "", instLatest, "hw.voltage.nominal", "V", gauge},
		{sysfs.Hwmon, "fan", "input", "", instStats, "hw.fan.speed", "rpm", gauge},
		{sysfs.Hwmon, "fan", "target", "", instLatest, "industrial.sensor.fan.target", "rpm", gauge},
		{sysfs.Hwmon, "pwm", "", "", instStats, "industrial.sensor.pwm", "1", gauge},
		{sysfs.Hwmon, "temp", "input", "", instStats, "hw.temperature", "Cel", gauge},
		{sysfs.Hwmon, "curr", "input", "", instStats, "industrial.sensor.current", "A", gauge},
		{sysfs.Hwmon, "power", "input", "", instStats, "hw.power", "W", gauge},
		{sysfs.Hwmon, "power", "average", "", instStats, "hw.power", "W", gauge},
		{sysfs.Hwmon, "energy", "input", "", instCumulative, "hw.energy", "J", sum},
		{sysfs.Hwmon, "humidity", "input", "", instStats, "industrial.sensor.humidity", "1", gauge},
	}
	for _, tt := range tests {
		t.Run(string(tt.sub)+"/"+tt.typ+"/"+tt.attr+tt.modifier, func(t *testing.T) {
			c := sysfs.Channel{
				Subsystem: tt.sub, DeviceName: "dev", ID: "platform/dev/x", Key: "x",
				Type: tt.typ, Attribute: tt.attr, Modifier: tt.modifier,
				Cumulative: tt.inst == instCumulative,
			}
			inst, ok := instrumentOf(c)
			require.True(t, ok)
			require.Equal(t, tt.inst, inst)

			e := newTestEmitter()
			if inst == instStats {
				e.stats(c, oneSample, []string{"mean"})
			} else {
				e.value(c, 1)
			}
			got := emitted(e)
			m, ok := got[tt.metric]
			require.True(t, ok, "no %s in %v", tt.metric, keys(got))
			assert.Equal(t, tt.unit, m.Unit())
			assert.Equal(t, tt.mtype, m.Type())
			require.Equal(t, 1, points(m).Len())
			_, hasStat := attr(points(m).At(0), attrStatistic)
			assert.Equal(t, inst == instStats, hasStat, "statistic attribute only on statistic gauges")
			if tt.modifier != "" && tt.metric != "hw.energy" {
				mod, _ := attr(points(m).At(0), attrModifier)
				assert.Equal(t, tt.modifier, mod)
			}
			if inst == instCumulative {
				assert.Equal(t, tt.typ != "count", m.Sum().IsMonotonic())
			}
			for name, gm := range got {
				ht, _ := attr(points(gm).At(0), attrType)
				assert.Equal(t, wantHWType(tt.metric), ht, "hw.type on %s", name)
			}
			if inst == instStats {
				require.Contains(t, got, "industrial.sensor.samples")
				assert.Len(t, got, 2)
			} else {
				assert.Len(t, got, 1)
			}
		})
	}
}

func keys(m map[string]pmetric.Metric) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestIntrusionIsStatusOnly(t *testing.T) {
	c := sysfs.Channel{Subsystem: sysfs.Hwmon, Type: "intrusion", ID: "p/intrusion0"}
	inst, ok := instrumentOf(c)
	require.True(t, ok)
	assert.Equal(t, instStatus, inst)

	// It has no value metric.
	e := newTestEmitter()
	e.stats(c, oneSample, []string{"min"})
	e.value(c, 1)
	assert.Empty(t, emitted(e))
}

func TestTypesWithoutMetric(t *testing.T) {
	for _, c := range []sysfs.Channel{
		{Subsystem: sysfs.IIO, Type: "timestamp"},
		{Subsystem: sysfs.IIO, Type: "index"},
		{Subsystem: sysfs.IIO, Type: "bogus"},
		{Subsystem: sysfs.Hwmon, Type: "bogus"},
	} {
		_, ok := instrumentOf(c)
		assert.False(t, ok, c.Type)

		// The emitter ignores them rather than panicking.
		e := newTestEmitter()
		e.stats(c, oneSample, []string{"min"})
		e.value(c, 1)
		assert.Empty(t, emitted(e))
	}
}

func TestStatsEmission(t *testing.T) {
	c := sysfs.Channel{
		Subsystem: sysfs.IIO, DeviceName: "lsm9ds1_accel", ID: "i2c-1/1-006b/accel_x", Key: "accel_x",
		Type: "accel", Axis: "x", Label: "chassis",
	}
	s := aggregate.Stats{Count: 5, Min: -1, Max: 3, Mean: 1, RMS: 2, PeakToPeak: 4}
	e := newTestEmitter()
	e.stats(c, s, []string{"min", "max", "mean", "rms", "peak_to_peak"})
	got := emitted(e)

	byStat := pointsBy(t, get(t, got, "industrial.sensor.acceleration"), attrStatistic)
	want := map[string]float64{"min": -1, "max": 3, "mean": 1, "rms": 2, "peak_to_peak": 4}
	require.Len(t, byStat, len(want))
	for stat, v := range want {
		dp := byStat[stat]
		assert.Equal(t, v, value(dp), stat)
		assert.Equal(t, map[string]any{
			"hw.id":                       "i2c-1/1-006b/accel_x",
			"hw.name":                     "chassis",
			attrLocation:                  "chassis",
			attrType:                      "acceleration",
			"industrial.sensor.subsystem": "iio",
			attrAxis:                      "x",
			attrStatistic:                 stat,
		}, dp.Attributes().AsRaw())
	}

	samples := points(get(t, got, "industrial.sensor.samples"))
	require.Equal(t, 1, samples.Len())
	assert.Equal(t, 5.0, value(samples.At(0)))
	assert.Equal(t, map[string]any{
		"hw.id":                       "i2c-1/1-006b/accel_x",
		"hw.name":                     "chassis",
		attrLocation:                  "chassis",
		attrType:                      "acceleration",
		"industrial.sensor.subsystem": "iio",
		attrAxis:                      "x",
	}, samples.At(0).Attributes().AsRaw())
}

// samples.dropped is reported per buffered channel, with the attributes of
// the channel's industrial.sensor.samples, hw.type included.
func TestDroppedEmission(t *testing.T) {
	c := sysfs.Channel{
		Subsystem: sysfs.IIO, DeviceName: "lsm9ds1_accel", ID: "i2c-1/1-006b/accel_x", Key: "accel_x",
		Type: "accel", Axis: "x", Label: "chassis",
	}
	e := newTestEmitter()
	e.stats(c, oneSample, []string{"mean"})
	e.dropped(c, 7)
	got := emitted(e)

	m := get(t, got, "industrial.sensor.samples.dropped")
	require.Equal(t, pmetric.MetricTypeSum, m.Type())
	assert.True(t, m.Sum().IsMonotonic())
	require.Equal(t, 1, points(m).Len())
	dp := points(m).At(0)
	assert.Equal(t, 7.0, value(dp))
	assert.Equal(t, points(get(t, got, "industrial.sensor.samples")).At(0).Attributes().AsRaw(), dp.Attributes().AsRaw())
	assert.Equal(t, "acceleration", dp.Attributes().AsRaw()[attrType])
}

func TestStatsZeroSamplesEmitsNothing(t *testing.T) {
	e := newTestEmitter()
	e.stats(sysfs.Channel{Subsystem: sysfs.IIO, Type: "temp", ID: "a/temp"}, aggregate.Stats{}, []string{"min"})
	assert.Empty(t, emitted(e))
}

func TestCommonAttributes(t *testing.T) {
	tests := []struct {
		name string
		c    sysfs.Channel
		want map[string]any
	}{
		{
			name: "label names the channel and gives its location",
			c:    sysfs.Channel{Subsystem: sysfs.Hwmon, DeviceName: "coretemp", ID: "platform/coretemp.0/temp1", Type: "temp", Attribute: "input", Label: "Package id 0"},
			want: map[string]any{"hw.id": "platform/coretemp.0/temp1", "hw.name": "Package id 0", attrLocation: "Package id 0", attrType: "temperature", "industrial.sensor.subsystem": "hwmon", attrStatistic: "mean"},
		},
		{
			name: "no label uses the device name",
			c:    sysfs.Channel{Subsystem: sysfs.Hwmon, DeviceName: "nct6775", ID: "platform/nct6775.656/in1", Type: "in", Attribute: "input"},
			want: map[string]any{"hw.id": "platform/nct6775.656/in1", "hw.name": "nct6775", attrType: "voltage", "industrial.sensor.subsystem": "hwmon", attrStatistic: "mean"},
		},
		{
			name: "no label and no name",
			c:    sysfs.Channel{Subsystem: sysfs.IIO, ID: "virtual/unnamed/temp", Type: "temp"},
			want: map[string]any{"hw.id": "virtual/unnamed/temp", "hw.name": "unnamed", attrType: "temperature", "industrial.sensor.subsystem": "iio", attrStatistic: "mean"},
		},
		{
			name: "iio voltage is a voltage component",
			c:    sysfs.Channel{Subsystem: sysfs.IIO, DeviceName: "ads1015", ID: "i2c-1/1-0048/voltage0", Type: "voltage"},
			want: map[string]any{"hw.id": "i2c-1/1-0048/voltage0", "hw.name": "ads1015", attrType: "voltage", "industrial.sensor.subsystem": "iio", attrStatistic: "mean"},
		},
		{
			name: "fan is a fan component",
			c:    sysfs.Channel{Subsystem: sysfs.Hwmon, DeviceName: "dell_smm", ID: "x/fan1", Type: "fan", Attribute: "input"},
			want: map[string]any{"hw.id": "x/fan1", "hw.name": "dell_smm", attrType: "fan", "industrial.sensor.subsystem": "hwmon", attrStatistic: "mean"},
		},
		{
			name: "no well-known hw.type: the industrial metric's name",
			c:    sysfs.Channel{Subsystem: sysfs.IIO, DeviceName: "light", ID: "platform/light/intensity_ir", Type: "intensity", Modifier: "ir"},
			want: map[string]any{"hw.id": "platform/light/intensity_ir", "hw.name": "light", attrType: "intensity", attrModifier: "ir", "industrial.sensor.subsystem": "iio", attrStatistic: "mean"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEmitter()
			e.stats(tt.c, oneSample, []string{"mean"})
			var found bool
			for name, m := range emitted(e) {
				if name == "industrial.sensor.samples" {
					continue
				}
				found = true
				assert.Equal(t, tt.want, points(m).At(0).Attributes().AsRaw())
			}
			assert.True(t, found)
		})
	}
}

func TestLatestAndCumulativeValues(t *testing.T) {
	tests := []struct {
		c      sysfs.Channel
		metric string
		want   map[string]any
	}{
		{
			c:      sysfs.Channel{Subsystem: sysfs.Hwmon, DeviceName: "nct6775", ID: "p/cpu0_vid", Type: "cpu", Attribute: "vid"},
			metric: "hw.voltage.nominal",
			want:   map[string]any{"hw.id": "p/cpu0_vid", "hw.name": "nct6775", attrType: "voltage", "industrial.sensor.subsystem": "hwmon"},
		},
		{
			c:      sysfs.Channel{Subsystem: sysfs.Hwmon, DeviceName: "dell_smm", ID: "p/fan1_target", Type: "fan", Attribute: "target", Label: "CPU Fan"},
			metric: "industrial.sensor.fan.target",
			want:   map[string]any{"hw.id": "p/fan1_target", "hw.name": "CPU Fan", attrLocation: "CPU Fan", attrType: "fan", "industrial.sensor.subsystem": "hwmon"},
		},
		{
			c:      sysfs.Channel{Subsystem: sysfs.IIO, DeviceName: "ina3221", ID: "p/energy", Type: "energy", Modifier: "odd", Cumulative: true},
			metric: "hw.energy",
			want:   map[string]any{"hw.id": "p/energy", "hw.name": "ina3221", attrType: "energy", "industrial.sensor.subsystem": "iio"},
		},
		{
			c:      sysfs.Channel{Subsystem: sysfs.IIO, DeviceName: "bmi160", ID: "p/steps", Type: "steps", Cumulative: true},
			metric: "industrial.sensor.steps",
			want:   map[string]any{"hw.id": "p/steps", "hw.name": "bmi160", attrType: "steps", "industrial.sensor.subsystem": "iio"},
		},
		{
			c:      sysfs.Channel{Subsystem: sysfs.IIO, DeviceName: "cnt", ID: "p/count0", Type: "count", Axis: "x", Cumulative: true},
			metric: "industrial.sensor.count",
			want:   map[string]any{"hw.id": "p/count0", "hw.name": "cnt", attrType: "count", attrAxis: "x", "industrial.sensor.subsystem": "iio"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.metric, func(t *testing.T) {
			e := newTestEmitter()
			e.value(tt.c, 42)
			got := emitted(e)
			require.Len(t, got, 1)
			dps := points(get(t, got, tt.metric))
			require.Equal(t, 1, dps.Len())
			assert.Equal(t, 42.0, value(dps.At(0)))
			assert.Equal(t, tt.want, dps.At(0).Attributes().AsRaw())
		})
	}
}

func TestLimits(t *testing.T) {
	tests := []struct {
		typ, kind, metric, unit string
	}{
		{"in", "low.degraded", "hw.voltage.limit", "V"},
		{"fan", "max", "hw.fan.speed.limit", "rpm"},
		{"temp", "high.critical", "hw.temperature.limit", "Cel"},
		{"curr", "low.critical", "industrial.sensor.current.limit", "A"},
		{"power", "max", "industrial.sensor.power.limit", "W"},
		{"humidity", "high.degraded", "industrial.sensor.humidity.limit", "1"},
	}
	for _, tt := range tests {
		t.Run(tt.typ, func(t *testing.T) {
			c := sysfs.Channel{Subsystem: sysfs.Hwmon, DeviceName: "chip", ID: "p/" + tt.typ + "1", Type: tt.typ, Attribute: "input", Label: "L"}
			e := newTestEmitter()
			e.limit(c, tt.kind, 7)
			got := emitted(e)
			require.Len(t, got, 1)
			m := get(t, got, tt.metric)
			assert.Equal(t, tt.unit, m.Unit())
			dps := points(m)
			require.Equal(t, 1, dps.Len())
			assert.Equal(t, 7.0, value(dps.At(0)))
			want := map[string]any{
				"hw.id": "p/" + tt.typ + "1", "hw.name": "L", attrLocation: "L",
				"hw.limit_type": tt.kind, "industrial.sensor.subsystem": "hwmon",
				attrType: map[string]string{
					"in": "voltage", "fan": "fan", "temp": "temperature",
					"curr": "current", "power": "power", "humidity": "humidity",
				}[tt.typ],
			}
			assert.Equal(t, want, dps.At(0).Attributes().AsRaw())
		})
	}

	t.Run("no limit metric for the type", func(t *testing.T) {
		e := newTestEmitter()
		e.limit(sysfs.Channel{Subsystem: sysfs.Hwmon, Type: "pwm", ID: "p/pwm1"}, "max", 1)
		assert.Empty(t, emitted(e))
	})
	t.Run("unknown limit kind", func(t *testing.T) {
		e := newTestEmitter()
		e.limit(sysfs.Channel{Subsystem: sysfs.Hwmon, Type: "temp", ID: "p/temp1"}, "emergency", 1)
		assert.Empty(t, emitted(e))
	})
}

func TestStatus(t *testing.T) {
	tests := []struct {
		name   string
		c      sysfs.Channel
		state  metadata.AttributeHwState
		hwType string
	}{
		{"ok temperature", sysfs.Channel{Subsystem: sysfs.Hwmon, DeviceName: "nvme", ID: "p/temp1", Type: "temp", Label: "Composite"}, metadata.AttributeHwStateOk, "temperature"},
		{"degraded voltage", sysfs.Channel{Subsystem: sysfs.Hwmon, DeviceName: "nct", ID: "p/in1", Type: "in"}, metadata.AttributeHwStateDegraded, "voltage"},
		{"failed fan", sysfs.Channel{Subsystem: sysfs.Hwmon, DeviceName: "nct", ID: "p/fan1", Type: "fan"}, metadata.AttributeHwStateFailed, "fan"},
		{"intrusion is the enclosure", sysfs.Channel{Subsystem: sysfs.Hwmon, DeviceName: "nct", ID: "p/intrusion0", Type: "intrusion"}, metadata.AttributeHwStateDegraded, "enclosure"},
		{"current uses its metric's name", sysfs.Channel{Subsystem: sysfs.Hwmon, DeviceName: "ina", ID: "p/curr1", Type: "curr"}, metadata.AttributeHwStateFailed, "current"},
		{"power uses power", sysfs.Channel{Subsystem: sysfs.Hwmon, DeviceName: "ina", ID: "p/power1", Type: "power"}, metadata.AttributeHwStateDegraded, "power"},
		{"humidity uses its metric's name", sysfs.Channel{Subsystem: sysfs.Hwmon, DeviceName: "sht", ID: "p/humidity1", Type: "humidity"}, metadata.AttributeHwStateOk, "humidity"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEmitter()
			e.status(tt.c, tt.state)
			got := emitted(e)
			require.Len(t, got, 1)
			m := get(t, got, "hw.status")
			assert.Equal(t, "1", m.Unit())
			assert.False(t, m.Sum().IsMonotonic())
			byState := pointsBy(t, m, "hw.state")
			require.Len(t, byState, 3, "one point per state: ok, degraded, failed")
			for state, dp := range byState {
				want := int64(0)
				if state == tt.state.String() {
					want = 1
				}
				assert.Equal(t, want, dp.IntValue(), state)
				_, hasStat := attr(dp, attrStatistic)
				assert.False(t, hasStat)
				ht, _ := attr(dp, attrType)
				assert.Equal(t, tt.hwType, ht)
				name, _ := attr(dp, "hw.name")
				assert.Equal(t, hwName(tt.c), name)
			}
		})
	}
}

func TestStateOf(t *testing.T) {
	tests := []struct {
		active []string
		want   metadata.AttributeHwState
	}{
		{nil, metadata.AttributeHwStateOk},
		{[]string{"alarm"}, metadata.AttributeHwStateDegraded},
		{[]string{"min_alarm"}, metadata.AttributeHwStateDegraded},
		{[]string{"max_alarm"}, metadata.AttributeHwStateDegraded},
		{[]string{"lcrit_alarm"}, metadata.AttributeHwStateDegraded},
		{[]string{"crit_alarm"}, metadata.AttributeHwStateFailed},
		{[]string{"fault"}, metadata.AttributeHwStateFailed},
		{[]string{"fault", "alarm"}, metadata.AttributeHwStateFailed},
		{[]string{"alarm", "crit_alarm", "max_alarm"}, metadata.AttributeHwStateFailed},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, stateOf(tt.active), "%v", tt.active)
	}
}

func TestRewriteUnits(t *testing.T) {
	md := pmetric.NewMetrics()
	ms := md.ResourceMetrics().AppendEmpty().ScopeMetrics().AppendEmpty().Metrics()
	for _, n := range []string{"hw.fan.speed", "hw.fan.speed.limit", "industrial.sensor.fan.target", "hw.temperature", "industrial.sensor.samples"} {
		m := ms.AppendEmpty()
		m.SetName(n)
		m.SetUnit("{rpm}")
	}
	rewriteUnits(md)
	got := byName(md)
	assert.Equal(t, "rpm", got["hw.fan.speed"].Unit())
	assert.Equal(t, "rpm", got["hw.fan.speed.limit"].Unit())
	assert.Equal(t, "rpm", got["industrial.sensor.fan.target"].Unit())
	assert.Equal(t, "{rpm}", got["hw.temperature"].Unit(), "only fan metrics are rewritten")
	assert.Equal(t, "{rpm}", got["industrial.sensor.samples"].Unit())
}

func TestDefaultStatistics(t *testing.T) {
	env := []string{"min", "max", "mean"}
	motion := []string{"min", "max", "mean", "rms", "peak_to_peak"}
	for _, typ := range []string{
		"temp", "humidityrelative", "humidity", "pressure", "illuminance", "intensity", "uvindex",
		"concentration", "massconcentration", "ph", "electricalconductivity", "resistance",
		"capacitance", "proximity", "distance", "fan", "pwm", "colortemp", "cct", "chromaticity",
		"coverage", "volumeflow", "activity", "attention", "positionrelative",
	} {
		assert.Equal(t, env, statistics(sysfs.Channel{Type: typ}, nil), typ)
	}
	for _, typ := range []string{
		"accel", "anglvel", "magn", "incli", "rot", "angl", "gravity", "velocity", "deltaangl",
		"deltavelocity", "altvoltage", "altcurrent", "phase", "frequency", "voltage", "in",
		"current", "curr", "power",
	} {
		assert.Equal(t, motion, statistics(sysfs.Channel{Type: typ}, nil), typ)
	}
	assert.Equal(t, env, statistics(sysfs.Channel{Type: "newtype"}, nil), "a type in neither list")
}

func TestStatisticsOverride(t *testing.T) {
	rule := &DeviceRule{Statistics: []string{"rms", "min", "rms"}}
	assert.Equal(t, []string{"min", "rms"}, statistics(sysfs.Channel{Type: "temp"}, rule), "canonical order, no repeats")
	assert.Equal(t, []string{"min", "max", "mean"}, statistics(sysfs.Channel{Type: "temp"}, &DeviceRule{}), "a rule without statistics keeps the defaults")
}

func TestNoStatisticsForValueChannels(t *testing.T) {
	rule := &DeviceRule{Statistics: []string{"max"}}
	for _, c := range []sysfs.Channel{
		{Subsystem: sysfs.IIO, Type: "steps", Cumulative: true},
		{Subsystem: sysfs.Hwmon, Type: "energy", Attribute: "input", Cumulative: true},
		{Subsystem: sysfs.Hwmon, Type: "fan", Attribute: "target"},
		{Subsystem: sysfs.Hwmon, Type: "cpu", Attribute: "vid"},
		{Subsystem: sysfs.Hwmon, Type: "intrusion"},
	} {
		assert.Empty(t, statistics(c, nil), c.Type)
		assert.Empty(t, statistics(c, rule), c.Type)
	}
}

// get returns the named metric, failing the test when it is missing.
func get(t *testing.T, got map[string]pmetric.Metric, name string) pmetric.Metric {
	t.Helper()
	m, ok := got[name]
	require.True(t, ok, "no %s in %v", name, keys(got))
	return m
}

// wantHWType is the hw.type rule of the sysfs sensors doc, written from the
// metric name: the well-known core value when one applies, else the
// first segment of the industrial metric's name after "industrial.sensor."
// (no dots, like core's values), else power or energy
// for the core metrics without a well-known value.
func wantHWType(metric string) string {
	switch metric {
	case "hw.temperature":
		return "temperature"
	case "hw.voltage", "hw.voltage.nominal":
		return "voltage"
	case "hw.fan.speed", "industrial.sensor.fan.target":
		return "fan"
	case "hw.power":
		return "power"
	case "hw.energy":
		return "energy"
	}
	name, _, _ := strings.Cut(strings.TrimPrefix(metric, "industrial.sensor."), ".")
	return name
}
