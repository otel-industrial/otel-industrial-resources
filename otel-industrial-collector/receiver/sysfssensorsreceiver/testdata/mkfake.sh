#!/bin/sh
# Capture a hwmon sysfs tree into a text manifest for the tests.
#
# Usage: testdata/mkfake.sh [SYSFS_ROOT] [OUTPUT]
#   SYSFS_ROOT defaults to /sys, OUTPUT to testdata/sysfs/hwmon-laptop.txt.
#
# The tree is not committed as files: kernel paths contain ':' (pci0000:00,
# PNP0C14:07), which Go module zips reject. The manifest has one entry per
# line, with paths relative to SYSFS_ROOT and real names kept:
#   f <path> <content>   regular file (sysfs values are one line)
#   l <path> <target>    symlink, target as the kernel reports it
#   d <path>             empty directory
# internal/sysfs/sysfstest materializes it into a test's temporary directory.
#
# Only the files the receiver reads are kept: name, and per channel the value
# (_input, _average, _target, _vid, pwmN), _label, the limits (_min, _max,
# _lcrit, _crit, _cap) and the alarms (_alarm, _min_alarm, _max_alarm,
# _lcrit_alarm, _crit_alarm, _fault). Each class/hwmon/hwmonN link and each
# device link keeps the kernel's relative target. Captured read-only, without
# root: a file the user can't read is skipped with a message.
set -eu

src=${1:-/sys}
out=${2:-$(dirname "$0")/sysfs/hwmon-laptop.txt}
pattern='^(name|(in|cpu|fan|pwm|temp|curr|power|energy|humidity|intrusion)[0-9]+(_(input|average|label|target|vid|min|max|lcrit|crit|cap|alarm|min_alarm|max_alarm|lcrit_alarm|crit_alarm|fault))?)$'
devroot=$(cd -P "$src/devices" && pwd -P)
tmp=$out.tmp

for h in "$src"/class/hwmon/hwmon*; do
	[ -L "$h" ] || continue
	real=$(cd -P "$h" && pwd -P)
	rel=devices${real#"$devroot"}
	printf 'l class/hwmon/%s %s\n' "${h##*/}" "$(readlink "$h")"
	if [ -L "$real/device" ]; then
		printf 'l %s/device %s\n' "$rel" "$(readlink "$real/device")"
	fi
	kept=0
	for f in "$real"/*; do
		b=${f##*/}
		if [ -L "$f" ] || [ ! -f "$f" ]; then continue; fi
		printf '%s\n' "$b" | grep -Eq "$pattern" || continue
		if ! v=$(cat "$f" 2>/dev/null); then
			echo "mkfake.sh: skipping unreadable $f" >&2
			continue
		fi
		printf 'f %s/%s %s\n' "$rel" "$b" "$v"
		kept=1
	done
	if [ "$kept" -eq 0 ]; then printf 'd %s\n' "$rel"; fi
done | LC_ALL=C sort >"$tmp"
mv "$tmp" "$out"
