package sysfssensorsreceiver

import (
	"slices"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sysfs"
)

var (
	envStatistics    = []string{"min", "max", "mean"}
	motionStatistics = []string{"min", "max", "mean", "rms", "peak_to_peak"}
)

// motionTypes get rms and peak_to_peak by default as well: motion, vibration
// and AC quantities, where the spread matters as much as the level. Every
// other type (environmental: temperature, humidity, pressure, light, fan,
// pwm and so on, and any type added later) gets min, max and mean.
var motionTypes = map[string]bool{
	"accel": true, "anglvel": true, "magn": true, "incli": true, "rot": true,
	"angl": true, "gravity": true, "velocity": true, "deltaangl": true,
	"deltavelocity": true, "altvoltage": true, "altcurrent": true, "phase": true,
	"frequency": true, "voltage": true, "in": true, "current": true, "curr": true,
	"power": true,
}

// statistics returns the statistics to report for a channel, in the order of
// validStatistics. A device rule's statistics replace the defaults. Channels
// reported as a latest value (cumulative, cpuN_vid, fanN_target) or as
// hw.status only have none.
func statistics(c sysfs.Channel, rule *DeviceRule) []string {
	if inst, ok := instrumentOf(c); ok && inst != instStats {
		return nil
	}
	if rule != nil && len(rule.Statistics) > 0 {
		var out []string
		for _, s := range validStatistics {
			if slices.Contains(rule.Statistics, s) {
				out = append(out, s)
			}
		}
		return out
	}
	if motionTypes[c.Type] {
		return motionStatistics
	}
	return envStatistics
}
