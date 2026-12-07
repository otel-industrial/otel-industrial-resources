package sysfssensorsreceiver

import (
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/aggregate"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/metadata"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sysfs"
)

// The mapping from kernel channel types to metrics follows the tables of
// semantic-conventions-industrial/docs/linux-sysfs-sensors.md.

// instrument is how a channel is reported.
type instrument int

const (
	// instStats is a gauge with one point per statistic over the interval.
	instStats instrument = iota
	// instLatest is a gauge with the latest value and no statistic
	// (cpuN_vid, fanN_target).
	instLatest
	// instCumulative is a sum with the latest value and no statistic.
	instCumulative
	// instStatus is hw.status only (intrusionN_alarm).
	instStatus
)

type builder = metadata.MetricsBuilder

type recordFunc func(b *builder, ts pcommon.Timestamp, val float64, id, name string,
	sub metadata.AttributeIndustrialSensorSubsystem, opts ...metadata.MetricAttributeOption)

type limitFunc func(b *builder, ts pcommon.Timestamp, val float64, id string,
	kind metadata.AttributeHwLimitType, name string, sub metadata.AttributeIndustrialSensorSubsystem,
	opts ...metadata.MetricAttributeOption)

// metricSpec is the metric a channel type is reported on.
type metricSpec struct {
	record recordFunc
	inst   instrument
	// axes is whether the metric carries industrial.sensor.axis and
	// industrial.sensor.modifier. The generated options set an attribute
	// whether or not the metric declares it, so this keeps them off the
	// metrics that don't.
	axes bool
	// hwType is the hw.type of the channel's points, on every metric of the
	// channel (see hwType).
	hwType string
}

func gauge(r recordFunc, hwType string) metricSpec {
	return metricSpec{record: r, inst: instStats, axes: true, hwType: hwType}
}

// metricSpecs maps a kernel type to its metric. Both subsystems share the
// names they have in common (temp, power, energy) and map them to the same
// metric; the other names belong to one subsystem.
var metricSpecs = map[string]metricSpec{
	// IIO
	"voltage":                gauge((*builder).RecordHwVoltageDataPoint, "voltage"),
	"current":                gauge((*builder).RecordIndustrialSensorCurrentDataPoint, "current"),
	"power":                  gauge((*builder).RecordHwPowerDataPoint, "power"),
	"accel":                  gauge((*builder).RecordIndustrialSensorAccelerationDataPoint, "acceleration"),
	"anglvel":                gauge((*builder).RecordIndustrialSensorAngularVelocityDataPoint, "angular_velocity"),
	"magn":                   gauge((*builder).RecordIndustrialSensorMagneticFieldDataPoint, "magnetic_field"),
	"illuminance":            gauge((*builder).RecordIndustrialSensorIlluminanceDataPoint, "illuminance"),
	"intensity":              gauge((*builder).RecordIndustrialSensorIntensityDataPoint, "intensity"),
	"proximity":              gauge((*builder).RecordIndustrialSensorProximityDataPoint, "proximity"),
	"temp":                   gauge((*builder).RecordHwTemperatureDataPoint, "temperature"),
	"incli":                  gauge((*builder).RecordIndustrialSensorInclinationDataPoint, "inclination"),
	"rot":                    gauge((*builder).RecordIndustrialSensorRotationDataPoint, "rotation"),
	"angl":                   gauge((*builder).RecordIndustrialSensorAngleDataPoint, "angle"),
	"capacitance":            gauge((*builder).RecordIndustrialSensorCapacitanceDataPoint, "capacitance"),
	"altvoltage":             gauge((*builder).RecordIndustrialSensorAltvoltageDataPoint, "altvoltage"),
	"cct":                    gauge((*builder).RecordIndustrialSensorCorrelatedColorTemperatureDataPoint, "correlated_color_temperature"),
	"pressure":               gauge((*builder).RecordIndustrialSensorPressureDataPoint, "pressure"),
	"humidityrelative":       gauge((*builder).RecordIndustrialSensorHumidityDataPoint, "humidity"),
	"activity":               gauge((*builder).RecordIndustrialSensorActivityDataPoint, "activity"),
	"steps":                  {record: (*builder).RecordIndustrialSensorStepsDataPoint, inst: instCumulative, axes: true, hwType: "steps"},
	"energy":                 {record: (*builder).RecordHwEnergyDataPoint, inst: instCumulative, hwType: "energy"},
	"distance":               gauge((*builder).RecordIndustrialSensorDistanceDataPoint, "distance"),
	"velocity":               gauge((*builder).RecordIndustrialSensorVelocityDataPoint, "velocity"),
	"concentration":          gauge((*builder).RecordIndustrialSensorConcentrationDataPoint, "concentration"),
	"resistance":             gauge((*builder).RecordIndustrialSensorResistanceDataPoint, "resistance"),
	"ph":                     gauge((*builder).RecordIndustrialSensorPhDataPoint, "ph"),
	"uvindex":                gauge((*builder).RecordIndustrialSensorUvIndexDataPoint, "uv_index"),
	"electricalconductivity": gauge((*builder).RecordIndustrialSensorElectricalConductivityDataPoint, "electrical_conductivity"),
	"count":                  {record: (*builder).RecordIndustrialSensorCountDataPoint, inst: instCumulative, axes: true, hwType: "count"},
	"gravity":                gauge((*builder).RecordIndustrialSensorGravityDataPoint, "gravity"),
	"positionrelative":       gauge((*builder).RecordIndustrialSensorPositionRelativeDataPoint, "position_relative"),
	"phase":                  gauge((*builder).RecordIndustrialSensorPhaseDataPoint, "phase"),
	"massconcentration":      gauge((*builder).RecordIndustrialSensorMassConcentrationDataPoint, "mass_concentration"),
	"deltaangl":              gauge((*builder).RecordIndustrialSensorDeltaAngleDataPoint, "delta_angle"),
	"deltavelocity":          gauge((*builder).RecordIndustrialSensorDeltaVelocityDataPoint, "delta_velocity"),
	"colortemp":              gauge((*builder).RecordIndustrialSensorColorTemperatureDataPoint, "color_temperature"),
	"chromaticity":           gauge((*builder).RecordIndustrialSensorChromaticityDataPoint, "chromaticity"),
	"attention":              gauge((*builder).RecordIndustrialSensorAttentionDataPoint, "attention"),
	"altcurrent":             gauge((*builder).RecordIndustrialSensorAltcurrentDataPoint, "altcurrent"),
	"coverage":               gauge((*builder).RecordIndustrialSensorCoverageDataPoint, "coverage"),
	"volumeflow":             gauge((*builder).RecordIndustrialSensorVolumeFlowDataPoint, "volume_flow"),
	"frequency":              gauge((*builder).RecordIndustrialSensorFrequencyDataPoint, "frequency"),
	// hwmon
	"in":        gauge((*builder).RecordHwVoltageDataPoint, "voltage"),
	"cpu":       {record: (*builder).RecordHwVoltageNominalDataPoint, inst: instLatest, hwType: "voltage"},
	"fan":       gauge((*builder).RecordHwFanSpeedDataPoint, "fan"),
	"pwm":       gauge((*builder).RecordIndustrialSensorPwmDataPoint, "pwm"),
	"curr":      gauge((*builder).RecordIndustrialSensorCurrentDataPoint, "current"),
	"humidity":  gauge((*builder).RecordIndustrialSensorHumidityDataPoint, "humidity"),
	"intrusion": {inst: instStatus, hwType: "enclosure"},
}

var (
	// Quaternion components are unitless, so they get their own metric; the
	// other rot modifiers (Euler angles, from_north_*) are angles.
	quaternionSpec = gauge((*builder).RecordIndustrialSensorRotationQuaternionDataPoint, "rotation")
	fanTargetSpec  = metricSpec{record: (*builder).RecordIndustrialSensorFanTargetDataPoint, inst: instLatest, axes: true, hwType: "fan"}
)

// limitSpecs maps an hwmon type to its .limit metric.
var limitSpecs = map[string]limitFunc{
	"in":       (*builder).RecordHwVoltageLimitDataPoint,
	"fan":      (*builder).RecordHwFanSpeedLimitDataPoint,
	"temp":     (*builder).RecordHwTemperatureLimitDataPoint,
	"curr":     (*builder).RecordIndustrialSensorCurrentLimitDataPoint,
	"power":    (*builder).RecordIndustrialSensorPowerLimitDataPoint,
	"humidity": (*builder).RecordIndustrialSensorHumidityLimitDataPoint,
}

// hwType is the hw.type of a channel's points. Core (semantic conventions
// v1.42.0, docs/hardware/common.md) says a well-known value MUST be used when
// one applies and a custom value MAY be used otherwise. The well-known values
// (model/hardware/registry.yaml) are battery, cpu, disk_controller,
// enclosure, fan, gpu, logical_disk, memory, network, physical_disk,
// power_supply, tape_drive, temperature and voltage. The rule, also stated in
// semantic-conventions-industrial/docs/linux-sysfs-sensors.md:
//
//   - the well-known value when one applies: temperature (temp), voltage (IIO
//     voltage, hwmon in, cpuN_vid, whose hw.voltage.nominal is a voltage
//     metric), fan (fan speed and target), enclosure (intrusion, note 9 of the
//     doc);
//   - otherwise, for an industrial.sensor.* metric, the first segment of the
//     metric name after "industrial.sensor.", so a single snake_case word
//     like the well-known values (current, humidity, mass_concentration;
//     rotation for both industrial.sensor.rotation and
//     industrial.sensor.rotation.quaternion);
//   - for the core metrics without a well-known value, power (hw.power; the
//     well-known power_supply is a PSU, not a power sensor) and energy
//     (hw.energy).
//
// The value comes from the channel's measurement metric, so it is the same on
// its .limit metric, hw.status and industrial.sensor.samples. "" for a type
// without a metric.
func hwType(c sysfs.Channel) string {
	s, _ := specFor(c)
	return s.hwType
}

// specFor returns the metric a channel is reported on, and false when its
// type has none.
func specFor(c sysfs.Channel) (metricSpec, bool) {
	switch {
	case c.Type == "rot" && (c.Modifier == "quaternion" || c.Modifier == "quaternionaxis"):
		return quaternionSpec, true
	case c.Subsystem == sysfs.Hwmon && c.Type == "fan" && c.Attribute == "target":
		return fanTargetSpec, true
	}
	s, ok := metricSpecs[c.Type]
	return s, ok
}

// instrumentOf reports how a channel is reported, and false when its type has
// no metric.
func instrumentOf(c sysfs.Channel) (instrument, bool) {
	s, ok := specFor(c)
	return s.inst, ok
}

// hwName is the channel's label, else the device's name, else "unnamed" (as
// in hw.id).
func hwName(c sysfs.Channel) string {
	switch {
	case c.Label != "":
		return c.Label
	case c.DeviceName != "":
		return c.DeviceName
	}
	return "unnamed"
}

func subsystemAttr(c sysfs.Channel) metadata.AttributeIndustrialSensorSubsystem {
	if c.Subsystem == sysfs.Hwmon {
		return metadata.AttributeIndustrialSensorSubsystemHwmon
	}
	return metadata.AttributeIndustrialSensorSubsystemIio
}

// baseOptions are hw.type, and hw.sensor_location when the channel has a
// label.
func baseOptions(c sysfs.Channel) []metadata.MetricAttributeOption {
	var opts []metadata.MetricAttributeOption
	if c.Label != "" {
		opts = append(opts, metadata.WithHwSensorLocationMetricAttribute(c.Label))
	}
	if t := hwType(c); t != "" {
		opts = append(opts, metadata.WithHwTypeMetricAttribute(t))
	}
	return opts
}

// axisOptions are baseOptions plus industrial.sensor.axis and
// industrial.sensor.modifier, when the channel has them.
func axisOptions(c sysfs.Channel) []metadata.MetricAttributeOption {
	opts := baseOptions(c)
	if c.Axis != "" {
		opts = append(opts, metadata.WithIndustrialSensorAxisMetricAttribute(c.Axis))
	}
	if c.Modifier != "" {
		opts = append(opts, metadata.WithIndustrialSensorModifierMetricAttribute(c.Modifier))
	}
	return opts
}

func options(c sysfs.Channel, s metricSpec) []metadata.MetricAttributeOption {
	if s.axes {
		return axisOptions(c)
	}
	return baseOptions(c)
}

// emitter records channel values on a metrics builder at one timestamp.
type emitter struct {
	mb *metadata.MetricsBuilder
	ts pcommon.Timestamp
}

func statValue(s aggregate.Stats, stat string) float64 {
	switch stat {
	case "min":
		return s.Min
	case "max":
		return s.Max
	case "rms":
		return s.RMS
	case "peak_to_peak":
		return s.PeakToPeak
	}
	return s.Mean
}

// stats records one point per statistic on the channel's metric, each with
// industrial.sensor.statistic, and the sample count on
// industrial.sensor.samples. A channel without samples records nothing.
func (e emitter) stats(c sysfs.Channel, s aggregate.Stats, which []string) {
	spec, ok := specFor(c)
	if !ok || spec.record == nil || s.Count == 0 {
		return
	}
	opts := options(c, spec)
	id, name, sub := c.ID, hwName(c), subsystemAttr(c)
	for _, stat := range which {
		o := append(opts[:len(opts):len(opts)], metadata.WithIndustrialSensorStatisticMetricAttribute(stat))
		spec.record(e.mb, e.ts, statValue(s, stat), id, name, sub, o...)
	}
	e.mb.RecordIndustrialSensorSamplesDataPoint(e.ts, float64(s.Count), id, name, sub, axisOptions(c)...)
}

// value records the latest value of a channel that has no statistics: the
// cumulative types and the hwmon latest-value attributes.
func (e emitter) value(c sysfs.Channel, v float64) {
	spec, ok := specFor(c)
	if !ok || spec.record == nil {
		return
	}
	spec.record(e.mb, e.ts, v, c.ID, hwName(c), subsystemAttr(c), options(c, spec)...)
}

// limit records an hwmon threshold on the type's .limit metric. kind is the
// hw.limit_type value.
func (e emitter) limit(c sysfs.Channel, kind string, v float64) {
	rec, ok := limitSpecs[c.Type]
	lt, known := metadata.MapAttributeHwLimitType[kind]
	if !ok || !known {
		return
	}
	rec(e.mb, e.ts, v, c.ID, lt, hwName(c), subsystemAttr(c), baseOptions(c)...)
}

// statusStates are the hw.state values a sysfs channel can be in. Core's
// hw.status is a state set: one point per possible state, 1 for the current
// one and 0 for the others. Alarm and fault flags can only say ok, degraded
// or failed; needs_cleaning and predicted_failure never apply to them, so
// they are not reported.
var statusStates = []metadata.AttributeHwState{
	metadata.AttributeHwStateOk,
	metadata.AttributeHwStateDegraded,
	metadata.AttributeHwStateFailed,
}

// status records hw.status for a channel in the given state.
func (e emitter) status(c sysfs.Channel, state metadata.AttributeHwState) {
	opts := baseOptions(c)
	for _, s := range statusStates {
		var v int64
		if s == state {
			v = 1
		}
		e.mb.RecordHwStatusDataPoint(e.ts, v, c.ID, hwName(c), s, subsystemAttr(c), opts...)
	}
}

// alarmState is the hw.state an active hwmon alarm or fault flag means:
// failed for _crit_alarm and _fault, degraded for the others.
func alarmState(kind string) metadata.AttributeHwState {
	if kind == "crit_alarm" || kind == "fault" {
		return metadata.AttributeHwStateFailed
	}
	return metadata.AttributeHwStateDegraded
}

// stateOf is the state of a channel with the given active alarms: the worst
// one wins, and no active alarm is ok.
func stateOf(active []string) metadata.AttributeHwState {
	state := metadata.AttributeHwStateOk
	for _, kind := range active {
		s := alarmState(kind)
		if s == metadata.AttributeHwStateFailed {
			return s
		}
		state = s
	}
	return state
}

// rpmMetrics are declared with unit {rpm} in metadata.yaml, because mdatagen
// only accepts UCUM units, but the semantic conventions say rpm.
var rpmMetrics = map[string]bool{
	"hw.fan.speed":                 true,
	"hw.fan.speed.limit":           true,
	"industrial.sensor.fan.target": true,
}

// rewriteUnits sets the semantic conventions' unit rpm on the fan metrics.
func rewriteUnits(md pmetric.Metrics) {
	rms := md.ResourceMetrics()
	for i := 0; i < rms.Len(); i++ {
		sms := rms.At(i).ScopeMetrics()
		for j := 0; j < sms.Len(); j++ {
			ms := sms.At(j).Metrics()
			for k := 0; k < ms.Len(); k++ {
				if m := ms.At(k); rpmMetrics[m.Name()] {
					m.SetUnit("rpm")
				}
			}
		}
	}
}

// dropped records on a buffered channel the scans its device lost to
// overruns, with the attributes of the channel's industrial.sensor.samples.
func (e emitter) dropped(c sysfs.Channel, n int64) {
	e.mb.RecordIndustrialSensorSamplesDroppedDataPoint(e.ts, float64(n), c.ID, hwName(c), subsystemAttr(c), axisOptions(c)...)
}
