package sysfs

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
)

// The device part of hw.id must not change when the kernel numbers hwmonN
// differently, for example after a reboot or a module reload.
//
//   - With a device link, it is the link's resolved target relative to
//     <root>/devices, such as "platform/coretemp.0".
//   - Without one, it is "virtual/<name>". When several such devices share a
//     name, each gets "/<n>" (1, 2, ...) in the numeric order of their hwmonN
//     names. That suffix is only stable while the set of unlinked devices with
//     that name, and the order of their numbers, stays the same.
//   - A device with an empty or unreadable name uses "unnamed" as its name.
//   - Devices whose links resolve to the same device get "/<name>" appended,
//     and "/<n>" after that when their names are equal too, ordered like the
//     virtual ones. A device alone on its parent keeps the plain ID.

// linkedID resolves the device part of hw.id for a device with a device link.
// devices is the resolved <root>/devices, or devErr why it couldn't be.
func linkedID(dir, devices string, devErr error) (string, error) {
	if devErr != nil {
		return "", devErr
	}
	target, err := filepath.EvalSymlinks(filepath.Join(dir, "device"))
	if err != nil {
		return "", err
	}
	return deviceRel(target, devices)
}

// iioLinkedID resolves the device part of hw.id for an IIO device that is a
// link into /sys/devices. The IIO device is itself a child of the device that
// owns it (the I2C client, the platform device), so the owner, the link
// target's parent, is what identifies it. A device registered directly under
// <root>/devices has no owner, so it is not linked and gets a virtual ID.
func iioLinkedID(dir, devices string, devErr error) (id string, linked bool, err error) {
	if devErr != nil {
		return "", false, devErr
	}
	target, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", false, err
	}
	rel, err := deviceRel(filepath.Dir(target), devices)
	if err != nil || rel == "." {
		return "", false, err
	}
	return rel, true, nil
}

// deviceRel is target relative to the resolved <root>/devices.
func deviceRel(target, devices string) (string, error) {
	rel, err := filepath.Rel(devices, target)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("device %s is outside %s", target, devices)
	}
	return filepath.ToSlash(rel), nil
}

// idName is the name used in an ID, "unnamed" when the name file is empty or
// unreadable.
func (d *sensorDevice) idName() string {
	if d.name == "" {
		return "unnamed"
	}
	return d.name
}

// byClass sorts devices in the numeric order of their hwmonN names.
func byClass(devs []*sensorDevice) {
	sort.SliceStable(devs, func(i, j int) bool { return numericLess(devs[i].class, devs[j].class) })
}

// assignVirtualIDs sets the ID of devices without a device link.
func assignVirtualIDs(devs []*sensorDevice) {
	byName := map[string][]*sensorDevice{}
	for _, d := range devs {
		if !d.linked {
			byName[d.idName()] = append(byName[d.idName()], d)
		}
	}
	for name, group := range byName {
		if len(group) == 1 {
			group[0].id = "virtual/" + name
			continue
		}
		byClass(group)
		for i, d := range group {
			d.id = "virtual/" + name + "/" + strconv.Itoa(i+1)
		}
	}
}

// separateSharedParents disambiguates linked devices whose device links
// resolve to the same device, which would otherwise share one hw.id. Each gets
// "/<name>" appended, and devices that also share a name get "/<n>" after it.
// A device alone on its parent keeps the plain ID.
func separateSharedParents(devs []*sensorDevice) {
	byID := map[string][]*sensorDevice{}
	for _, d := range devs {
		if d.linked {
			byID[d.id] = append(byID[d.id], d)
		}
	}
	for id, group := range byID {
		if len(group) == 1 {
			continue
		}
		byName := map[string][]*sensorDevice{}
		for _, d := range group {
			byName[d.idName()] = append(byName[d.idName()], d)
		}
		for name, same := range byName {
			if len(same) == 1 {
				same[0].id = id + "/" + name
				continue
			}
			byClass(same)
			for i, d := range same {
				d.id = id + "/" + name + "/" + strconv.Itoa(i+1)
			}
		}
	}
}

// numericLess orders names that differ only in a trailing number
// ("hwmon2" before "hwmon10", "2" before "10").
func numericLess(a, b string) bool {
	if len(a) != len(b) {
		return len(a) < len(b)
	}
	return a < b
}
