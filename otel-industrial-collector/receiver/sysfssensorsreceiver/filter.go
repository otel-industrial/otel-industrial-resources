package sysfssensorsreceiver

import (
	"path"
	"strings"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sysfs"
)

// deviceID is the device part of a channel's hw.id.
func deviceID(c sysfs.Channel) string {
	return strings.TrimSuffix(c.ID, "/"+c.Key)
}

// glob reports whether value matches pattern; an empty pattern matches
// everything. Patterns are checked by Config.Validate, so a malformed one
// only matches nothing.
func glob(pattern string, values ...string) bool {
	if pattern == "" {
		return true
	}
	for _, v := range values {
		if ok, _ := path.Match(pattern, v); ok {
			return true
		}
	}
	return false
}

// matches reports whether the channel matches every non-empty field. Device
// matches the device name, the device part of hw.id, or the whole hw.id.
func (f Filter) matches(c sysfs.Channel) bool {
	return (f.Subsystem == "" || f.Subsystem == string(c.Subsystem)) &&
		glob(f.Device, c.DeviceName, deviceID(c), c.ID) &&
		glob(f.Type, c.Type)
}

func anyMatch(filters []Filter, c sysfs.Channel) bool {
	for _, f := range filters {
		if f.matches(c) {
			return true
		}
	}
	return false
}

// selected reports whether a channel is collected: it matches an include
// filter (or there are none) and no exclude filter.
func (cfg *Config) selected(c sysfs.Channel) bool {
	return (len(cfg.Include) == 0 || anyMatch(cfg.Include, c)) && !anyMatch(cfg.Exclude, c)
}

// ruleFor returns the first device rule that matches the channel, or nil.
func (cfg *Config) ruleFor(c sysfs.Channel) *DeviceRule {
	for i := range cfg.Devices {
		if cfg.Devices[i].Match.matches(c) {
			return &cfg.Devices[i]
		}
	}
	return nil
}
