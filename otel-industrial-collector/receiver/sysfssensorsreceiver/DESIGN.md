# Sysfs Sensors Receiver: Design Notes

This document records why the receiver works the way it does. User-facing
documentation lives in [README.md](./README.md), the metric mapping in
[linux-sysfs-sensors.md](../../../semantic-conventions-industrial/docs/linux-sysfs-sensors.md),
and the development workflow in [CONTRIBUTING.md](./CONTRIBUTING.md).

## Goals

- Read every IIO and hwmon channel type the kernel defines.
- Report what happened over the collection interval, not one instant.
- Use only the Go standard library. Write to sysfs only for buffered
  capture, and put back everything written.
- Keep names and units stable across hardware.

## Design decisions

- **Statistics, not samples.** A single reading misses peaks and vibration.
  Each channel reports min, max and mean, and RMS and peak-to-peak for motion
  and AC types, as one gauge per type with the `industrial.sensor.statistic`
  attribute. This keeps core metric names such as `hw.temperature` intact and
  follows the pattern core uses for `hw.<type>.limit` and `hw.limit_type`.
  Cumulative types are emitted as sums with no statistic: energy as a
  monotonic sum, and counts as a non-monotonic sum (an UpDownCounter),
  since a counter device can count down or be preset.
- **Two samplers, one aggregator.** Each channel has a running aggregate
  (min, max, sum, sum of squares, count) behind a mutex. A scrape takes a
  snapshot and resets it. The polling sampler reads sysfs at a configured rate
  per IIO device. The buffered sampler reads scans from `/dev/iio:deviceN`
  and feeds the same aggregator.
- **Buffered capture records and restores.** Every sysfs file the buffered
  sampler writes is read first, and written back in reverse order when it
  stops, so the device ends as it started. The device node is opened before
  any write, so the commonest failure (`EACCES`) changes nothing. A device
  that can't capture falls back to polling with one WARN, and is retried only
  when its device node changes (a replug) or it reappears, not every scrape.
  A frequency file that rejects the rate as an invalid value (`EINVAL`,
  `ERANGE`) is not a failure: it is unchanged, so nothing is recorded, and
  the device keeps its own rate, with one WARN per start. Chips with
  discrete rates reject the rates they don't list, and the stock `iio_dummy`
  rejects every rate.
- **Buffered mode is per device.** While a buffer is on, drivers refuse
  sysfs reads of the device (`iio_device_claim_direct` fails, `EBUSY`), so
  the scraper decides membership per device before reading anything. Every
  channel with a scan element joins the capture, and the device's other
  channels are skipped, not read and failed, while the sampler runs.
- **Overruns against a monotonic clock.** IIO scan timestamps follow
  `CLOCK_REALTIME` by default, so an NTP step would look like billions of
  lost scans. Counting measures from a reference (the first scan and
  Start, or the scan after a step), not from the previous read: after a
  stall the gap shows in a read with almost no time since the one before.
  Timestamps that go backwards, or move further than the elapsed time on
  the injected clock plus the buffer's span, are clock steps and count
  nothing. There is no cap on the scan count: a device running a few
  percent fast would exceed it and stop counting real losses. A forward
  step under the slack counts up to slack/period false drops, once. The
  scraper keeps each device's count across sampler restarts, so the
  cumulative sum never goes down.
- **Device node identity.** A replug is recognized by a new device node
  (`os.SameFile`, which compares device and inode). devtmpfs gives a new node
  a new inode, so this needs no syscall-level access.
- **hwmon is read once per scrape.** Chips cache on `update_interval`, so
  faster polling only repeats a value.
- **Discovery runs on every scrape.** It is a directory listing. Devices that
  appear or disappear start and stop samplers, and scale and offset changes are
  picked up within one interval.
- **Identity.** `hw.id` is the device's path under `/sys/devices` plus the
  channel, never `hwmonN` or `iio:deviceN`, which renumber across reboots.
  Channels that would collide get a suffix. `hw.name` is the device name, and
  `hw.sensor_location` comes from the channel label.
- **Root path.** All file access goes through `root_path` and `dev_path`, so
  tests run against fake trees and containers can use a host mount.
- **Injected clock.** Pollers and buffered samplers take a clock, so tests
  advance a fake clock.
- **Partial scrapes.** A transient read error skips that sample and is
  reported as a partial scrape error. A channel with no samples in an interval
  emits nothing, so there are no stale or invented values.

## Known limitations

See the Limitations section of [README.md](./README.md).

## Roadmap

- IIO events are out of scope.
