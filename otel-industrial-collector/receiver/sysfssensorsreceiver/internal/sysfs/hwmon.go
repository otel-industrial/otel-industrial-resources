package sysfs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

// Conversions and limit kinds follow the hwmon tables of
// semantic-conventions-industrial/docs/linux-sysfs-sensors.md.

// hwmonFile matches a channel file: type, index, and the suffix after "_".
var hwmonFile = regexp.MustCompile(`^(in|cpu|fan|pwm|temp|curr|power|energy|humidity|intrusion)([0-9]+)(?:_([a-z_]+))?$`)

// hwmonTypeOrder is the order of sysfs-interface.rst, used to sort channels.
var hwmonTypeOrder = map[string]int{
	"in": 0, "cpu": 1, "fan": 2, "pwm": 3, "temp": 4,
	"curr": 5, "power": 6, "energy": 7, "humidity": 8, "intrusion": 9,
}

// hwmonInput describes a type read from <type>N_input.
type hwmonInput struct {
	scale      float64
	cumulative bool
	limits     map[string]string // limit suffix to hw.limit_type
}

var fullLimits = map[string]string{
	"min":   "low.degraded",
	"max":   "high.degraded",
	"lcrit": "low.critical",
	"crit":  "high.critical",
}

// _emergency and _lemergency are not collected: core hw.limit_type has no
// emergency level.
var hwmonInputs = map[string]hwmonInput{
	"in":       {scale: 1e-3, limits: fullLimits},
	"fan":      {scale: 1, limits: map[string]string{"min": "low.degraded", "max": "max"}},
	"temp":     {scale: 1e-3, limits: fullLimits},
	"curr":     {scale: 1e-3, limits: fullLimits},
	"power":    {scale: 1e-6, limits: map[string]string{"max": "high.degraded", "crit": "high.critical", "cap": "max"}},
	"energy":   {scale: 1e-6, cumulative: true},
	"humidity": {scale: 1e-5, limits: map[string]string{"min": "low.degraded", "max": "high.degraded"}},
}

var (
	limitOrder = []string{"min", "max", "lcrit", "crit", "cap"}
	alarmOrder = []string{"alarm", "min_alarm", "max_alarm", "lcrit_alarm", "crit_alarm", "fault"}
)

// sensorDevice is one hwmon or IIO device entry.
type sensorDevice struct {
	class  string // hwmonN
	dir    string // <root>/class/hwmon/hwmonN
	name   string
	linked bool // has a device link
	id     string
	files  []string
}

// Discover lists channels under root for the enabled subsystems, sorted by
// hw.id. A device that can't be read or identified is left out, and the
// returned error (errors.Join of one error per device) says why; the other
// devices' channels are still returned. hwmon channels come first, then IIO.
func Discover(root string, hwmon, iio bool) ([]Channel, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("sysfs: %w", err)
	}
	var chs []Channel
	var errs []error
	if hwmon {
		c, err := discoverHwmon(root)
		chs, errs = append(chs, c...), append(errs, err)
	}
	if iio {
		c, err := discoverIIO(root)
		chs, errs = append(chs, c...), append(errs, err)
	}
	return chs, errors.Join(errs...)
}

func discoverHwmon(root string) ([]Channel, error) {
	classDir := filepath.Join(root, "class", "hwmon")
	entries, err := os.ReadDir(classDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("sysfs: %w", err)
	}

	devices, devErr := filepath.EvalSymlinks(filepath.Join(root, "devices"))
	var devs []*sensorDevice
	var errs []error
	for _, e := range entries {
		d := &sensorDevice{class: e.Name(), dir: filepath.Join(classDir, e.Name())}
		if err := d.scan(devices, devErr); err != nil {
			errs = append(errs, fmt.Errorf("sysfs: skipping %s: %w", d.dir, err))
			continue
		}
		devs = append(devs, d)
	}
	assignVirtualIDs(devs)
	separateSharedParents(devs)
	// IDs are unique now, so the order doesn't depend on ties.
	sort.Slice(devs, func(i, j int) bool { return devs[i].id < devs[j].id })

	var chs []Channel
	for _, d := range devs {
		chs = append(chs, d.channels()...)
	}
	return chs, errors.Join(errs...)
}

// scan lists the device's files, reads its name and, when it has a device
// link, resolves its ID.
func (d *sensorDevice) scan(devices string, devErr error) error {
	entries, err := os.ReadDir(d.dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() == "device" {
			d.linked = true
		}
		d.files = append(d.files, e.Name())
	}
	d.name = readLine(filepath.Join(d.dir, "name"))
	if d.linked {
		d.id, err = linkedID(d.dir, devices, devErr)
	}
	return err
}

type group struct{ typ, index string }

// channels builds the device's channels, ordered by type and index.
func (d *sensorDevice) channels() []Channel {
	files := map[group]map[string]string{}
	var groups []group
	for _, name := range d.files {
		m := hwmonFile.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		g := group{m[1], m[2]}
		if files[g] == nil {
			files[g] = map[string]string{}
			groups = append(groups, g)
		}
		files[g][m[3]] = filepath.Join(d.dir, name)
	}
	sort.Slice(groups, func(i, j int) bool {
		a, b := groups[i], groups[j]
		if a.typ != b.typ {
			return hwmonTypeOrder[a.typ] < hwmonTypeOrder[b.typ]
		}
		return numericLess(a.index, b.index)
	})

	var chs []Channel
	for _, g := range groups {
		chs = append(chs, d.groupChannels(g, files[g])...)
	}
	return chs
}

// groupChannels builds the channels of one type and index. files maps the
// suffix after "<type><index>_" to the file's path ("" for pwmN itself).
func (d *sensorDevice) groupChannels(g group, files map[string]string) []Channel {
	base := Channel{
		Subsystem:  Hwmon,
		DeviceDir:  d.dir,
		DeviceName: d.name,
		Type:       g.typ,
		Index:      g.index,
		Label:      readLine(files["label"]),
	}
	key := g.typ + g.index
	value := func(k, attr, file string, scale float64) []Channel {
		if !readable(file) {
			return nil
		}
		c := base
		c.Key, c.ID, c.Attribute, c.ValueFile, c.Scale = k, d.id+"/"+k, attr, file, scale
		return []Channel{c}
	}

	switch g.typ {
	case "pwm":
		return value(key, "", files[""], 1.0/255)
	case "cpu":
		return value(key+"_vid", "vid", files["vid"], 1e-3)
	case "intrusion":
		f, ok := files["alarm"]
		if !ok {
			return nil
		}
		c := base
		c.Key, c.ID, c.Scale = key, d.id+"/"+key, 1
		c.Alarms = []Alarm{{Kind: "alarm", File: f}}
		return []Channel{c}
	}

	in := hwmonInputs[g.typ]
	c := base
	c.Key, c.ID, c.Attribute, c.ValueFile = key, d.id+"/"+key, "input", files["input"]
	if c.ValueFile == "" && g.typ == "power" && files["average"] != "" {
		c.Attribute, c.ValueFile = "average", files["average"]
	}
	if c.ValueFile == "" {
		c.ValueFile = filepath.Join(d.dir, key+"_input")
	}
	c.Scale, c.Cumulative = in.scale, in.cumulative
	for _, s := range limitOrder {
		if kind, ok := in.limits[s]; ok && files[s] != "" {
			c.Limits = append(c.Limits, Limit{Kind: kind, File: files[s]})
		}
	}
	for _, s := range alarmOrder {
		if files[s] != "" {
			c.Alarms = append(c.Alarms, Alarm{Kind: s, File: files[s]})
		}
	}

	var chs []Channel
	if _, fault := files["fault"]; fault || readable(c.ValueFile) {
		chs = append(chs, c)
	}
	if g.typ == "fan" {
		chs = append(chs, value(key+"_target", "target", files["target"], 1)...)
	}
	return chs
}

// readable reports whether path holds a number now.
func readable(path string) bool {
	_, err := readNumber(path)
	return err == nil
}
