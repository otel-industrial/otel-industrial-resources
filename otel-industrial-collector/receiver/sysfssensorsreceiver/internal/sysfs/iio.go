package sysfs

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Conversions follow the IIO table of
// semantic-conventions-industrial/docs/linux-sysfs-sensors.md. The kernel
// names come from iio_chan_type_name_spec and iio_modifier_names in
// drivers/iio/industrialio-core.c. A channel is read as
// (raw + offset) * scale, where the driver's scale and offset are in the kernel
// unit of the type, and the factor below converts to the semconv unit.

// iioType describes a type read from in_<type>..._raw or _input.
type iioType struct {
	factor     float64
	cumulative bool
}

// timestamp and index are in the kernel's list but are not measurements to
// emit, so they are left out. rot is listed with the angle factor, and
// iioFactor picks 1 for its quaternion modifiers.
var iioTypes = map[string]iioType{
	"voltage":                {factor: 1e-3},
	"current":                {factor: 1e-3},
	"power":                  {factor: 1e-3},
	"accel":                  {factor: 1},
	"anglvel":                {factor: 1},
	"magn":                   {factor: 1e-4}, // gauss to tesla
	"illuminance":            {factor: 1},
	"intensity":              {factor: 1},
	"proximity":              {factor: 1},
	"temp":                   {factor: 1e-3},
	"incli":                  {factor: math.Pi / 180},
	"rot":                    {factor: math.Pi / 180},
	"angl":                   {factor: 1},
	"capacitance":            {factor: 1e-9},
	"altvoltage":             {factor: 1e-3},
	"cct":                    {factor: 1},
	"pressure":               {factor: 1000}, // kPa to Pa
	"humidityrelative":       {factor: 1e-5}, // milli-percent to a ratio
	"activity":               {factor: 1e-2},
	"steps":                  {factor: 1, cumulative: true},
	"energy":                 {factor: 1, cumulative: true},
	"distance":               {factor: 1},
	"velocity":               {factor: 1},
	"concentration":          {factor: 1e-2},
	"resistance":             {factor: 1},
	"ph":                     {factor: 1},
	"uvindex":                {factor: 1},
	"electricalconductivity": {factor: 1},
	"count":                  {factor: 1, cumulative: true},
	"gravity":                {factor: 1},
	"positionrelative":       {factor: 1e-5},
	"phase":                  {factor: 1},
	"massconcentration":      {factor: 1e-6}, // ug/m3 to g/m3
	"deltaangl":              {factor: 1},
	"deltavelocity":          {factor: 1},
	"colortemp":              {factor: 1},
	"chromaticity":           {factor: 1},
	"attention":              {factor: 1e-2},
	"altcurrent":             {factor: 1e-3},
	"coverage":               {factor: 1e-2},
	"volumeflow":             {factor: 1},
	"frequency":              {factor: 1},
}

// iioFile matches the body of a channel file name, the part between "in_" and
// the "_raw", "_input", "_scale" or "_offset" suffix:
// <type>[<index>[-<type><index>]][_<modifier>]. A differential channel has
// two indexes and, by industrialio-core.c (__iio_chan_prefix_emit), no
// modifier: Index is "<positive>-<negative>" and Key keeps the kernel's name
// ("voltage1-voltage2"). The modifier group also takes a driver's
// extend_name, which is reported verbatim like a modifier.
var iioFile = regexp.MustCompile(`^([a-z]+)([0-9]*)(?:-([a-z]+)([0-9]+))?(?:_(.+))?$`)

var iioSuffixes = []string{"raw", "input", "scale", "offset"}

// iioDerived are the last words of the kernel's derived-value attributes
// (in_<type>_peak_raw, _trough_raw, _mean_raw, _quadrature_correction_raw),
// which are not the channel's own reading. They can follow an axis
// (in_accel_x_peak_raw) or a longer modifier (in_accel_xyz_squared_peak_raw).
var iioDerived = []string{"peak", "trough", "mean", "quadrature_correction"}

// isDerived reports whether the modifier names a derived-value attribute.
func isDerived(mod string) bool {
	for _, s := range iioDerived {
		if mod == s || strings.HasSuffix(mod, "_"+s) {
			return true
		}
	}
	return false
}

// iioQuaternion lists the components in the order of each file's values. For
// in_rot_quaternion_raw, Documentation/ABI/testing/sysfs-bus-iio says "using
// a format x y z w". For in_rot_quaternionaxis_raw it says "{x, y, z}
// components of the quaternion vector".
var iioQuaternion = map[string][]string{
	"quaternion":     {"x", "y", "z", "w"},
	"quaternionaxis": {"x", "y", "z"},
}

// iioFactor is the factor from the kernel unit to the semconv unit. Quaternion
// components are unitless, and the other rot modifiers (pitch, yaw, roll,
// from_north_*) are degrees.
func iioFactor(typ, modifier string) float64 {
	if _, ok := iioQuaternion[modifier]; typ == "rot" && ok {
		return 1
	}
	return iioTypes[typ].factor
}

func discoverIIO(root string) ([]Channel, error) {
	busDir := filepath.Join(root, "bus", "iio", "devices")
	entries, err := os.ReadDir(busDir)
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
		// The bus also lists triggers (triggerN).
		if !strings.HasPrefix(e.Name(), "iio:device") {
			continue
		}
		d := &sensorDevice{class: e.Name(), dir: filepath.Join(busDir, e.Name())}
		if err := d.scanIIO(e.Type()&fs.ModeSymlink != 0, devices, devErr); err != nil {
			errs = append(errs, fmt.Errorf("sysfs: skipping %s: %w", d.dir, err))
			continue
		}
		devs = append(devs, d)
	}
	assignVirtualIDs(devs)
	separateSharedParents(devs)
	sort.Slice(devs, func(i, j int) bool { return devs[i].id < devs[j].id })

	var chs []Channel
	for _, d := range devs {
		cs, err := d.iioChannels()
		chs, errs = append(chs, cs...), append(errs, err)
	}
	return chs, errors.Join(errs...)
}

// scanIIO lists the device's files, reads its name and, when its entry is a
// link into the device tree, resolves its ID.
func (d *sensorDevice) scanIIO(isLink bool, devices string, devErr error) error {
	if isLink {
		var err error
		if d.id, d.linked, err = iioLinkedID(d.dir, devices, devErr); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(d.dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		d.files = append(d.files, e.Name())
	}
	d.name = readLine(filepath.Join(d.dir, "name"))
	return nil
}

// iioChannels builds the device's channels, ordered by type, index and
// modifier. A channel whose scale or offset file can't be read is left out
// and reported in the returned error.
func (d *sensorDevice) iioChannels() ([]Channel, error) {
	// files maps a body to its attribute files by suffix.
	files := map[string]map[string]string{}
	var bodies []string
	for _, name := range d.files {
		rest, ok := strings.CutPrefix(name, "in_")
		if !ok {
			continue
		}
		for _, s := range iioSuffixes {
			body, ok := strings.CutSuffix(rest, "_"+s)
			if !ok {
				continue
			}
			if files[body] == nil {
				files[body] = map[string]string{}
				bodies = append(bodies, body)
			}
			files[body][s] = filepath.Join(d.dir, name)
		}
	}

	var chs []Channel
	var errs []error
	for _, body := range bodies {
		f := files[body]
		value := f["input"]
		processed := value != ""
		if !processed {
			value = f["raw"]
		}
		m := iioFile.FindStringSubmatch(body)
		if value == "" || m == nil {
			continue
		}
		typ, idx, typ2, idx2, mod := m[1], m[2], m[3], m[4], m[5]
		if _, ok := iioTypes[typ]; !ok || isDerived(mod) {
			continue
		}
		diff := typ2 != ""
		if diff {
			if typ2 != typ || idx == "" {
				continue
			}
			idx += "-" + idx2
		}

		c := Channel{
			Subsystem:  IIO,
			DeviceDir:  d.dir,
			DeviceName: d.name,
			Type:       typ,
			Index:      idx,
			Key:        body,
			ValueFile:  value,
			Scale:      1,
			Cumulative: iioTypes[typ].cumulative,
		}
		if mod == "x" || mod == "y" || mod == "z" {
			c.Axis = mod
		} else {
			c.Modifier = mod
		}

		// The processed value (_input) is already scaled, so scale and offset
		// don't apply to it. Otherwise a channel's own file wins over the one
		// shared by type (in_<type>_scale, in_<type>-<type>_scale for
		// differential channels). Absent means scale 1 and offset 0.
		if !processed {
			shared := typ
			if diff {
				shared += "-" + typ
			}
			var err error
			if c.Scale, err = iioNumber(files, "scale", 1, body, shared); err == nil {
				c.Offset, err = iioNumber(files, "offset", 0, body, shared)
			}
			if err != nil {
				errs = append(errs, err)
				continue
			}
		}
		c.Scale *= iioFactor(typ, mod)

		if axes, ok := iioQuaternion[mod]; ok && typ == "rot" {
			for i, a := range axes {
				q := c
				q.Axis, q.Key, q.Values, q.Position = a, body+"_"+a, len(axes), i
				q.ID = d.id + "/" + q.Key
				chs = append(chs, q)
			}
			continue
		}
		c.ID = d.id + "/" + c.Key
		chs = append(chs, c)
	}

	sort.SliceStable(chs, func(i, j int) bool {
		a, b := chs[i], chs[j]
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		// A differential index ("1-2") sorts by its first number.
		ai, _, _ := strings.Cut(a.Index, "-")
		bi, _, _ := strings.Cut(b.Index, "-")
		if ai != bi {
			return numericLess(ai, bi)
		}
		if a.Index != b.Index {
			return a.Index < b.Index
		}
		if a.Modifier != b.Modifier {
			return a.Modifier < b.Modifier
		}
		return a.Position < b.Position
	})
	return chs, errors.Join(errs...)
}

// iioNumber reads the first existing "<name>_<kind>" file among the bodies, in
// order, and returns def when none exists.
func iioNumber(files map[string]map[string]string, kind string, def float64, bodies ...string) (float64, error) {
	for _, b := range bodies {
		if path, ok := files[b][kind]; ok {
			return readNumber(path)
		}
	}
	return def, nil
}
