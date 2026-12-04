// Package sysfs discovers Linux sensor channels under a sysfs root and reads
// their values converted to the units of the semantic conventions. It only
// parses files, so it builds and is tested on any platform.
package sysfs

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Subsystem is the kernel subsystem a channel comes from.
type Subsystem string

const (
	IIO   Subsystem = "iio"
	Hwmon Subsystem = "hwmon"
)

// Channel is one readable measurement.
type Channel struct {
	Subsystem  Subsystem
	DeviceDir  string // absolute path of hwmonN or iio:deviceX under root
	DeviceName string // contents of name
	ID         string // stable hw.id: device part (see Discover) + "/" + Key
	Type       string // kernel type: "temp", "in", "accel", ...
	Index      string // "1", "" when none
	Axis       string // "x", "y", "z", quaternion "" (rot reports 4 values)
	Modifier   string // "ir", "clear", ...
	Label      string // contents of _label, "" when none
	Key        string // unique within device: e.g. "temp1", "fan1_target", "accel_x"
	// Attribute is the hwmon file suffix the value comes from: "input",
	// "average" (power without _input), "target" (fanN_target), "vid"
	// (cpuN_vid), or "" for pwmN, alarm-only channels and IIO. Type alone
	// can't tell fanN_target from fanN_input, which map to different metrics.
	Attribute string
	ValueFile string // file to read: *_input or *_raw; "" for alarm-only channels (intrusion)
	// Scale and Offset are captured at discovery. A driver can change them at
	// runtime, so staleness is bounded by how often the caller rediscovers.
	Scale      float64 // multiply after offset (IIO) or the hwmon milli/micro factor
	Offset     float64 // added to raw before Scale (IIO); 0 for hwmon
	Cumulative bool    // energy, steps, count
	// Values and Position describe a ValueFile that holds several
	// space-separated values (IIO quaternions): Values is how many, Position
	// the index of this channel's value. Values is 0 for ordinary one-value files.
	Values   int
	Position int
	Limits   []Limit // hwmon only
	Alarms   []Alarm // hwmon only
}

// Limit is a threshold file. Kind is the exact core hw.limit_type value.
type Limit struct{ Kind, File string }

// Alarm is a flag file. Kind is the hwmon suffix: "alarm", "min_alarm",
// "max_alarm", "lcrit_alarm", "crit_alarm" or "fault".
type Alarm struct{ Kind, File string }

// Read returns the converted value of the channel: (raw + Offset) * Scale.
func (c Channel) Read() (float64, error) {
	if c.ValueFile == "" {
		return 0, fmt.Errorf("sysfs: channel %s has no value file", c.ID)
	}
	if c.Values > 1 {
		v, err := readField(c.ValueFile, c.Position, c.Values)
		if err != nil {
			return 0, err
		}
		return c.apply(v), nil
	}
	return c.convert(c.ValueFile)
}

// ReadLimit returns the value of one of the channel's limits, converted like
// the channel's value.
func (c Channel) ReadLimit(l Limit) (float64, error) {
	return c.convert(l.File)
}

// ReadAlarm reports whether an alarm or fault flag is set.
func ReadAlarm(a Alarm) (bool, error) {
	v, err := readNumber(a.File)
	return v != 0, err
}

func (c Channel) convert(path string) (float64, error) {
	v, err := readNumber(path)
	if err != nil {
		return 0, err
	}
	return c.apply(v), nil
}

func (c Channel) apply(v float64) float64 { return (v + c.Offset) * c.Scale }

// readNumber reads a one-line numeric sysfs file. A failed read keeps the
// *fs.PathError (path and errno, such as EAGAIN or ENODATA from a driver).
func readNumber(path string) (float64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("sysfs: %w", err)
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
	if err != nil {
		return 0, fmt.Errorf("sysfs: %s: %w", path, err)
	}
	return v, nil
}

// readField reads a sysfs file of n space-separated numbers and returns the
// one at position pos.
func readField(path string, pos, n int) (float64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("sysfs: %w", err)
	}
	fields := strings.Fields(string(b))
	if len(fields) != n {
		return 0, fmt.Errorf("sysfs: %s: want %d values, got %d", path, n, len(fields))
	}
	v, err := strconv.ParseFloat(fields[pos], 64)
	if err != nil {
		return 0, fmt.Errorf("sysfs: %s: %w", path, err)
	}
	return v, nil
}

// readFields reads a sysfs file of n space-separated numbers.
func readFields(path string, n int) ([]float64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("sysfs: %w", err)
	}
	fields := strings.Fields(string(b))
	if len(fields) != n {
		return nil, fmt.Errorf("sysfs: %s: want %d values, got %d", path, n, len(fields))
	}
	vals := make([]float64, n)
	for i, f := range fields {
		v, err := strconv.ParseFloat(f, 64)
		if err != nil {
			return nil, fmt.Errorf("sysfs: %s: %w", path, err)
		}
		vals[i] = v
	}
	return vals, nil
}

// readLine returns the trimmed contents of a one-line text file, or "" when
// it can't be read.
func readLine(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// File returns the shared multi-value file this channel reads from, or "" for
// ordinary one-value channels. A caller that samples several channels of one
// file reads it once with ReadAll and hands the values to Pick, so the values
// all come from the same hardware sample.
func (c Channel) File() string {
	if c.Values > 1 {
		return c.ValueFile
	}
	return ""
}

// ReadAll reads every value of the channel's multi-value file in one read.
func (c Channel) ReadAll() ([]float64, error) {
	if c.File() == "" {
		return nil, fmt.Errorf("sysfs: channel %s is not a multi-value channel", c.ID)
	}
	return readFields(c.ValueFile, c.Values)
}

// Pick returns this channel's converted value out of vals, as read by ReadAll.
func (c Channel) Pick(vals []float64) (float64, error) {
	if c.Values < 2 || len(vals) != c.Values || c.Position < 0 || c.Position >= len(vals) {
		return 0, fmt.Errorf("sysfs: channel %s: cannot pick position %d of %d values", c.ID, c.Position, len(vals))
	}
	return c.apply(vals[c.Position]), nil
}

// Convert returns a raw value of the channel, such as one decoded from a
// buffer scan, converted as Read converts the value it reads:
// (raw + Offset) * Scale. It only applies to channels read from _raw, since
// a processed (_input) value has no raw form.
func (c Channel) Convert(raw float64) float64 { return c.apply(raw) }

// ScanKey is the channel's key in a decoded buffer scan
// (iiobuf.Layout.Decode). For an ordinary channel it is Key, which is the
// scan element's name (the scan_elements/in_<name>_en file). A component of a
// multi-value file (a quaternion) is one value of a repeated element, so its
// key is the element, Key without the axis, then "#" and Position, which
// follows iioQuaternion's x y z w order.
func (c Channel) ScanKey() string {
	if c.Values > 1 {
		return strings.TrimSuffix(c.Key, "_"+c.Axis) + "#" + strconv.Itoa(c.Position)
	}
	return c.Key
}
