# Sysfs Sensors Receiver: Design Notes

This document records why the receiver works the way it does. User-facing
documentation lives in [README.md](./README.md), the metric mapping in
[linux-sysfs-sensors.md](../../../semantic-conventions-industrial/docs/linux-sysfs-sensors.md),
and the development workflow in [CONTRIBUTING.md](./CONTRIBUTING.md).

## Goals

- Read every IIO and hwmon channel type the kernel defines.
- Report what happened over the collection interval, not one instant.
- Use only the Go standard library, and never write to sysfs.
- Keep names and units stable across hardware.

## Design decisions

- **Statistics, not samples.** A single reading misses peaks and vibration.
  Each channel reports min, max and mean, and RMS and peak-to-peak for motion
  and AC types, as one gauge per type with the `industrial.sensor.statistic`
  attribute. This keeps core metric names such as `hw.temperature` intact and
  follows the pattern core uses for `hw.<type>.limit` and `hw.limit_type`.
  Cumulative types (energy, counts) are emitted as monotonic sums with no
  statistic.
- **Two samplers, one aggregator.** Each channel has a running aggregate
  (min, max, sum, sum of squares, count) behind a mutex. A scrape takes a
  snapshot and resets it. Today's sampler polls sysfs at a configured rate per
  IIO device. A buffered sampler that reads `/dev/iio:deviceN` is planned and
  would feed the same aggregator.
- **hwmon is read once per scrape.** Chips cache on `update_interval`, so
  faster polling only repeats a value.
- **Discovery runs on every scrape.** It is a directory listing. Devices that
  appear or disappear start and stop pollers, and scale and offset changes are
  picked up within one interval.
- **Identity.** `hw.id` is the device's path under `/sys/devices` plus the
  channel, never `hwmonN` or `iio:deviceN`, which renumber across reboots.
  Channels that would collide get a suffix. `hw.name` is the device name, and
  `hw.sensor_location` comes from the channel label.
- **Root path.** All file access goes through `root_path` and `dev_path`, so
  tests run against fake trees and containers can use a host mount.
- **Injected clock.** Pollers take a clock, so tests advance a fake clock.
- **Partial scrapes.** A transient read error skips that sample and is
  reported as a partial scrape error. A channel with no samples in an interval
  emits nothing, so there are no stale or invented values.

## Known limitations

See the Limitations section of [README.md](./README.md).

## Roadmap

- IIO buffered capture, with fallback to polling.
- IIO events are out of scope.
