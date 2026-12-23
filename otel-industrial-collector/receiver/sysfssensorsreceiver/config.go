package sysfssensorsreceiver

import (
	"errors"
	"fmt"
	"math"
	"path"
	"slices"

	"go.opentelemetry.io/collector/scraper/scraperhelper"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/metadata"
)

// maxSampleRate is the highest sampling rate, in Hz, the receiver accepts.
const maxSampleRate = 10000

const (
	subsystemIIO   = "iio"
	subsystemHwmon = "hwmon"

	modePoll     = "poll"
	modeBuffered = "buffered"
)

var validStatistics = []string{"min", "max", "mean", "rms", "peak_to_peak"}

// Config is the configuration of the sysfs sensors receiver.
type Config struct {
	scraperhelper.ControllerConfig `mapstructure:",squash"`
	metadata.MetricsBuilderConfig  `mapstructure:",squash"`

	// RootPath is where sysfs is mounted. Set it to the host mount when the
	// collector runs in a container.
	RootPath string `mapstructure:"root_path"`
	// DevPath is where /dev is mounted, for buffered IIO capture.
	DevPath string `mapstructure:"dev_path"`
	// Hwmon configures hardware monitoring (hwmon) sensors.
	Hwmon HwmonConfig `mapstructure:"hwmon"`
	// IIO configures Industrial I/O (IIO) sensors.
	IIO IIOConfig `mapstructure:"iio"`
	// Include limits collection to channels matching any filter. Empty means all.
	Include []Filter `mapstructure:"include"`
	// Exclude skips channels matching any filter.
	Exclude []Filter `mapstructure:"exclude"`
	// Devices are per-device overrides; the first match wins.
	Devices []DeviceRule `mapstructure:"devices"`
}

// HwmonConfig configures the hwmon subsystem.
type HwmonConfig struct {
	Enabled bool `mapstructure:"enabled"`
}

// IIOConfig configures the IIO subsystem.
type IIOConfig struct {
	Enabled bool `mapstructure:"enabled"`
	// SampleRate is the sysfs polling rate per IIO device, in Hz. 0 reads
	// once per scrape.
	SampleRate float64 `mapstructure:"sample_rate"`
}

// Filter matches sensor channels. Empty fields match everything.
type Filter struct {
	// Subsystem is "", "iio" or "hwmon".
	Subsystem string `mapstructure:"subsystem"`
	// Device is a path.Match glob on the device name or hw.id.
	Device string `mapstructure:"device"`
	// Type is a path.Match glob on the kernel channel type.
	Type string `mapstructure:"type"`
}

// DeviceRule overrides sampling for the devices it matches.
type DeviceRule struct {
	Match Filter `mapstructure:"match"`
	// Mode is "" or "poll" (sysfs polling) or "buffered" (IIO buffered capture).
	Mode string `mapstructure:"mode"`
	// SampleRate in Hz. 0 inherits iio.sample_rate.
	SampleRate float64 `mapstructure:"sample_rate"`
	// Statistics is a subset of min, max, mean, rms, peak_to_peak.
	Statistics []string `mapstructure:"statistics"`
}

// Validate checks the configuration and reports every problem found.
func (c *Config) Validate() error {
	var errs []error
	if c.RootPath == "" {
		errs = append(errs, errors.New("root_path: must not be empty"))
	}
	if c.DevPath == "" {
		errs = append(errs, errors.New("dev_path: must not be empty"))
	}
	if !c.Hwmon.Enabled && !c.IIO.Enabled {
		errs = append(errs, errors.New("hwmon.enabled, iio.enabled: at least one subsystem must be enabled"))
	}
	errs = append(errs, validateSampleRate("iio.sample_rate", c.IIO.SampleRate))
	for i, f := range c.Include {
		errs = append(errs, f.validate(fmt.Sprintf("include[%d]", i)))
	}
	for i, f := range c.Exclude {
		errs = append(errs, f.validate(fmt.Sprintf("exclude[%d]", i)))
	}
	for i, d := range c.Devices {
		errs = append(errs, d.validate(fmt.Sprintf("devices[%d]", i)))
	}
	return errors.Join(errs...)
}

func (f Filter) validate(field string) error {
	var errs []error
	if f.Subsystem != "" && f.Subsystem != subsystemIIO && f.Subsystem != subsystemHwmon {
		errs = append(errs, fmt.Errorf("%s.subsystem: unknown subsystem %q; use %q or %q", field, f.Subsystem, subsystemIIO, subsystemHwmon))
	}
	errs = append(errs, validateGlob(field+".device", f.Device), validateGlob(field+".type", f.Type))
	return errors.Join(errs...)
}

func (d DeviceRule) validate(field string) error {
	errs := []error{d.Match.validate(field + ".match")}
	if d.Mode != "" && d.Mode != modePoll && d.Mode != modeBuffered {
		errs = append(errs, fmt.Errorf("%s.mode: unknown mode %q; use %q or %q", field, d.Mode, modePoll, modeBuffered))
	}
	errs = append(errs, validateSampleRate(field+".sample_rate", d.SampleRate))
	for _, s := range d.Statistics {
		if !slices.Contains(validStatistics, s) {
			errs = append(errs, fmt.Errorf("%s.statistics: unknown statistic %q", field, s))
		}
	}
	return errors.Join(errs...)
}

func validateGlob(field, pattern string) error {
	if _, err := path.Match(pattern, ""); err != nil {
		return fmt.Errorf("%s: malformed pattern %q: %w", field, pattern, err)
	}
	return nil
}

func validateSampleRate(field string, hz float64) error {
	if math.IsNaN(hz) || math.IsInf(hz, 0) {
		return fmt.Errorf("%s: must be a finite number, got %v", field, hz)
	}
	if hz < 0 || hz > maxSampleRate {
		return fmt.Errorf("%s: must be between 0 and %d Hz, got %v", field, maxSampleRate, hz)
	}
	return nil
}
