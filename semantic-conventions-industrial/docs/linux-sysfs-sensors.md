# Linux sysfs sensors (IIO and hwmon)

**Status: development.**

This page maps every Linux sensor channel type to the metric the sysfs sensors
receiver emits for it: the metric name, the unit, the factor that converts the
kernel's value to that unit, and the instrument. The receiver reads its
conversion table from here. Names from the core semantic conventions (`hw.*`)
are used where core defines one. Everything else is defined in
[`model/sensor/`](../model/sensor/) under `industrial.sensor.*`. The metric names
link to their full definitions, generated from the model.

## Sources

- Linux kernel, `master` at `007722b8211f` (2026-12-03):
  `include/uapi/linux/iio/types.h` (`enum iio_chan_type`, `enum iio_modifier`),
  `drivers/iio/industrialio-core.c` (`iio_chan_type_name_spec`,
  `iio_modifier_names`), `Documentation/ABI/testing/sysfs-bus-iio` ("Units
  after application of scale and offset"),
  `Documentation/hwmon/sysfs-interface.rst` and
  `Documentation/ABI/testing/sysfs-class-hwmon` (the `Unit:` lines).
- OpenTelemetry semantic conventions v1.42.0: `model/hardware/*.yaml` and
  `docs/general/metrics.md` ("Instrument units").

## Reading the tables

- **Kernel type** is the string the kernel uses in the sysfs file name:
  `in_<type>Y_raw` for IIO, `<type>Y_input` for hwmon.
- **Kernel unit** is the unit after `(raw + offset) * scale` for IIO (or of
  `_input` when the driver provides it), and the `Unit:` line of the hwmon ABI.
- **Factor** multiplies the kernel value to give the value in **Unit**.
- **Instrument** `gauge` is emitted once per statistic, with
  `industrial.sensor.statistic`. `counter` and `updowncounter` carry the
  latest value and no statistic.

## IIO channel types

All 44 strings of `iio_chan_type_name_spec`. `rot` has two rows because its
modifiers carry two different quantities.

| Kernel type            | Subsystem | Kernel unit   | Metric                                                                                                                          | Unit      | Factor | Instrument    | Emitted                                              |
| ---------------------- | --------- | ------------- | ------------------------------------------------------------------------------------------------------------------------------- | --------- | ------ | ------------- | ---------------------------------------------------- |
| voltage                | iio       | mV            | [`hw.voltage`](core-metrics.md#hwvoltage)                                                                                       | `V`       | 0.001  | gauge         | yes                                                  |
| current                | iio       | mA            | [`industrial.sensor.current`](registry/industrial/metrics.md#industrialsensorcurrent)                                           | `A`       | 0.001  | gauge         | yes                                                  |
| power                  | iio       | mW            | [`hw.power`](core-metrics.md#hwpower)                                                                                           | `W`       | 0.001  | gauge         | yes                                                  |
| accel                  | iio       | m/s^2         | [`industrial.sensor.acceleration`](registry/industrial/metrics.md#industrialsensoracceleration)                                 | `m/s2`    | 1      | gauge         | yes                                                  |
| anglvel                | iio       | rad/s         | [`industrial.sensor.angular_velocity`](registry/industrial/metrics.md#industrialsensorangular_velocity)                         | `rad/s`   | 1      | gauge         | yes                                                  |
| magn                   | iio       | Gauss         | [`industrial.sensor.magnetic_field`](registry/industrial/metrics.md#industrialsensormagnetic_field)                             | `T`       | 0.0001 | gauge         | yes                                                  |
| illuminance            | iio       | lux           | [`industrial.sensor.illuminance`](registry/industrial/metrics.md#industrialsensorilluminance)                                   | `lx`      | 1      | gauge         | yes                                                  |
| intensity              | iio       | unitless (1)  | [`industrial.sensor.intensity`](registry/industrial/metrics.md#industrialsensorintensity)                                       | `1`       | 1      | gauge         | yes                                                  |
| proximity              | iio       | m (2)         | [`industrial.sensor.proximity`](registry/industrial/metrics.md#industrialsensorproximity)                                       | `m`       | 1      | gauge         | yes                                                  |
| temp                   | iio       | millidegree C | [`hw.temperature`](core-metrics.md#hwtemperature)                                                                               | `Cel`     | 0.001  | gauge         | yes                                                  |
| incli                  | iio       | degrees (3)   | [`industrial.sensor.inclination`](registry/industrial/metrics.md#industrialsensorinclination)                                   | `rad`     | pi/180 | gauge         | yes                                                  |
| rot (angles)           | iio       | degrees (4)   | [`industrial.sensor.rotation`](registry/industrial/metrics.md#industrialsensorrotation)                                         | `rad`     | pi/180 | gauge         | yes                                                  |
| rot (quaternion)       | iio       | unitless (4)  | [`industrial.sensor.rotation.quaternion`](registry/industrial/metrics.md#industrialsensorrotationquaternion)                    | `1`       | 1      | gauge         | yes                                                  |
| angl                   | iio       | rad           | [`industrial.sensor.angle`](registry/industrial/metrics.md#industrialsensorangle)                                               | `rad`     | 1      | gauge         | yes                                                  |
| timestamp              | iio       | ns            | none                                                                                                                            | none      | none   | none          | no: sample time of buffered capture, used internally |
| capacitance            | iio       | nF            | [`industrial.sensor.capacitance`](registry/industrial/metrics.md#industrialsensorcapacitance)                                   | `F`       | 1e-9   | gauge         | yes                                                  |
| altvoltage             | iio       | mV            | [`industrial.sensor.altvoltage`](registry/industrial/metrics.md#industrialsensoraltvoltage)                                     | `V`       | 0.001  | gauge         | yes                                                  |
| cct                    | iio       | K (5)         | [`industrial.sensor.correlated_color_temperature`](registry/industrial/metrics.md#industrialsensorcorrelated_color_temperature) | `K`       | 1      | gauge         | yes                                                  |
| pressure               | iio       | kPa           | [`industrial.sensor.pressure`](registry/industrial/metrics.md#industrialsensorpressure)                                         | `Pa`      | 1000   | gauge         | yes                                                  |
| humidityrelative       | iio       | m%            | [`industrial.sensor.humidity`](registry/industrial/metrics.md#industrialsensorhumidity)                                         | `1`       | 1e-5   | gauge         | yes                                                  |
| activity               | iio       | %             | [`industrial.sensor.activity`](registry/industrial/metrics.md#industrialsensoractivity)                                         | `1`       | 0.01   | gauge         | yes                                                  |
| steps                  | iio       | steps         | [`industrial.sensor.steps`](registry/industrial/metrics.md#industrialsensorsteps)                                               | `{step}`  | 1      | counter       | yes                                                  |
| energy                 | iio       | J             | [`hw.energy`](core-metrics.md#hwenergy)                                                                                         | `J`       | 1      | counter       | yes                                                  |
| distance               | iio       | m             | [`industrial.sensor.distance`](registry/industrial/metrics.md#industrialsensordistance)                                         | `m`       | 1      | gauge         | yes                                                  |
| velocity               | iio       | m/s           | [`industrial.sensor.velocity`](registry/industrial/metrics.md#industrialsensorvelocity)                                         | `m/s`     | 1      | gauge         | yes                                                  |
| concentration          | iio       | %             | [`industrial.sensor.concentration`](registry/industrial/metrics.md#industrialsensorconcentration)                               | `1`       | 0.01   | gauge         | yes                                                  |
| resistance             | iio       | ohm           | [`industrial.sensor.resistance`](registry/industrial/metrics.md#industrialsensorresistance)                                     | `Ohm`     | 1      | gauge         | yes                                                  |
| ph                     | iio       | pH            | [`industrial.sensor.ph`](registry/industrial/metrics.md#industrialsensorph)                                                     | `[pH]`    | 1      | gauge         | yes                                                  |
| uvindex                | iio       | UV index      | [`industrial.sensor.uv_index`](registry/industrial/metrics.md#industrialsensoruv_index)                                         | `1`       | 1      | gauge         | yes                                                  |
| electricalconductivity | iio       | S/m           | [`industrial.sensor.electrical_conductivity`](registry/industrial/metrics.md#industrialsensorelectrical_conductivity)           | `S/m`     | 1      | gauge         | yes                                                  |
| count                  | iio       | counts (6)    | [`industrial.sensor.count`](registry/industrial/metrics.md#industrialsensorcount)                                               | `{count}` | 1      | updowncounter | yes                                                  |
| index                  | iio       | counts (6)    | none                                                                                                                            | none      | none   | none          | no: deprecated positional reference, used internally |
| gravity                | iio       | m/s^2         | [`industrial.sensor.gravity`](registry/industrial/metrics.md#industrialsensorgravity)                                           | `m/s2`    | 1      | gauge         | yes                                                  |
| positionrelative       | iio       | m%            | [`industrial.sensor.position_relative`](registry/industrial/metrics.md#industrialsensorposition_relative)                       | `1`       | 1e-5   | gauge         | yes                                                  |
| phase                  | iio       | rad           | [`industrial.sensor.phase`](registry/industrial/metrics.md#industrialsensorphase)                                               | `rad`     | 1      | gauge         | yes                                                  |
| massconcentration      | iio       | ug/m^3        | [`industrial.sensor.mass_concentration`](registry/industrial/metrics.md#industrialsensormass_concentration)                     | `g/m3`    | 1e-6   | gauge         | yes                                                  |
| deltaangl              | iio       | rad           | [`industrial.sensor.delta_angle`](registry/industrial/metrics.md#industrialsensordelta_angle)                                   | `rad`     | 1      | gauge         | yes                                                  |
| deltavelocity          | iio       | m/s           | [`industrial.sensor.delta_velocity`](registry/industrial/metrics.md#industrialsensordelta_velocity)                             | `m/s`     | 1      | gauge         | yes                                                  |
| colortemp              | iio       | K             | [`industrial.sensor.color_temperature`](registry/industrial/metrics.md#industrialsensorcolor_temperature)                       | `K`       | 1      | gauge         | yes                                                  |
| chromaticity           | iio       | CIE 1931 x, y | [`industrial.sensor.chromaticity`](registry/industrial/metrics.md#industrialsensorchromaticity)                                 | `1`       | 1      | gauge         | yes                                                  |
| attention              | iio       | %             | [`industrial.sensor.attention`](registry/industrial/metrics.md#industrialsensorattention)                                       | `1`       | 0.01   | gauge         | yes                                                  |
| altcurrent             | iio       | mA            | [`industrial.sensor.altcurrent`](registry/industrial/metrics.md#industrialsensoraltcurrent)                                     | `A`       | 0.001  | gauge         | yes                                                  |
| coverage               | iio       | %             | [`industrial.sensor.coverage`](registry/industrial/metrics.md#industrialsensorcoverage)                                         | `1`       | 0.01   | gauge         | yes                                                  |
| volumeflow             | iio       | m^3/s         | [`industrial.sensor.volume_flow`](registry/industrial/metrics.md#industrialsensorvolume_flow)                                   | `m3/s`    | 1      | gauge         | yes                                                  |
| frequency              | iio       | Hz            | [`industrial.sensor.frequency`](registry/industrial/metrics.md#industrialsensorfrequency)                                       | `Hz`      | 1      | gauge         | yes                                                  |

Notes:

1. `intensity` is "unit-less light intensity" in the ABI. One ABI entry, for
   CIE 1931 `x`, `y`, `z` channels, gives nanowatts per square meter; drivers
   using it are rare, and the receiver reports the scaled value with unit `1`.
2. The ABI says `proximity` is in meters after scale and offset, and also that
   most proximity sensors are unitless with higher values meaning closer.
   The receiver follows the ABI unit.
3. The ABI says degrees. HID inclinometers convert to radians in the driver
   (`hid-sensor-attributes.c`), which contradicts the ABI; the receiver
   follows the ABI.
4. Euler angles (`pitch`, `yaw`, `roll`) are degrees per the ABI. Rotation
   from north (`from_north_*`) has no unit in the ABI; HID compasses report
   degrees, so degrees is used. Quaternion components (`quaternion`,
   `quaternionaxis`) are unitless; the component is `industrial.sensor.axis`
   (`x`, `y`, `z`, `w`).
5. `cct` has no ABI entry and no in-tree driver. It is correlated color
   temperature, so kelvin is assumed.
6. `count` and `index` are deprecated in favor of the Counter subsystem.
   Counts can go down (`count_direction`), so `count` is an `updowncounter`,
   not a `counter`.

## hwmon types

Every type in `Documentation/hwmon/sysfs-interface.rst`.

| Kernel type         | Subsystem | Kernel unit       | Metric                                                                                     | Unit  | Factor | Instrument    | Emitted                    |
| ------------------- | --------- | ----------------- | ------------------------------------------------------------------------------------------ | ----- | ------ | ------------- | -------------------------- |
| in                  | hwmon     | mV                | [`hw.voltage`](core-metrics.md#hwvoltage)                                                  | `V`   | 0.001  | gauge         | yes                        |
| cpu (`cpuY_vid`)    | hwmon     | mV                | [`hw.voltage.nominal`](core-metrics.md#hwvoltagenominal)                                   | `V`   | 0.001  | gauge         | yes, latest value only (7) |
| fan                 | hwmon     | rpm               | [`hw.fan.speed`](core-metrics.md#hwfanspeed)                                               | `rpm` | 1      | gauge         | yes                        |
| fan (`fanY_target`) | hwmon     | rpm               | [`industrial.sensor.fan.target`](registry/industrial/metrics.md#industrialsensorfantarget) | `rpm` | 1      | gauge         | yes, latest value only     |
| pwm                 | hwmon     | 0 to 255          | [`industrial.sensor.pwm`](registry/industrial/metrics.md#industrialsensorpwm)              | `1`   | 1/255  | gauge         | yes                        |
| temp                | hwmon     | millidegree C (8) | [`hw.temperature`](core-metrics.md#hwtemperature)                                          | `Cel` | 0.001  | gauge         | yes                        |
| curr                | hwmon     | mA                | [`industrial.sensor.current`](registry/industrial/metrics.md#industrialsensorcurrent)      | `A`   | 0.001  | gauge         | yes                        |
| power               | hwmon     | uW                | [`hw.power`](core-metrics.md#hwpower)                                                      | `W`   | 1e-6   | gauge         | yes                        |
| energy              | hwmon     | uJ                | [`hw.energy`](core-metrics.md#hwenergy)                                                    | `J`   | 1e-6   | counter       | yes                        |
| humidity            | hwmon     | m%                | [`industrial.sensor.humidity`](registry/industrial/metrics.md#industrialsensorhumidity)    | `1`   | 1e-5   | gauge         | yes                        |
| intrusion           | hwmon     | 0 or 1            | [`hw.status`](core-metrics.md#hwstatus)                                                    | `1`   | 1      | updowncounter | yes (9)                    |

Notes:

7. `cpuY_vid` is the CPU core reference voltage the CPU asks the regulator
   for, so it is the core `hw.voltage.nominal` ("Nominal (expected) voltage"),
   not a measurement.
8. A few drivers report `temp` in millivolts for thermistor inputs (the ABI
   notes this on `tempY_max`). The receiver treats `temp` as millidegrees.
9. `intrusionY_alarm` is an alarm flag, so it maps to the core `hw.status`
   with `hw.type` `enclosure` and `hw.state` `degraded` (1 while intrusion is
   detected), as for the other hwmon alarms below.

### Limits

hwmon thresholds go to the core `hw.<type>.limit` metric where core defines
one, otherwise to `industrial.sensor.<type>.limit`, with `hw.limit_type`.
Core has no `hw.power.limit` (only `hw.power_supply.limit`, for power
supplies), so power limits use `industrial.sensor.power.limit`.

| hwmon type | Limit metric                                                                                       | Unit  | Factor |
| ---------- | -------------------------------------------------------------------------------------------------- | ----- | ------ |
| in         | [`hw.voltage.limit`](core-metrics.md#hwvoltagelimit)                                               | `V`   | 0.001  |
| fan        | [`hw.fan.speed.limit`](core-metrics.md#hwfanspeedlimit)                                            | `rpm` | 1      |
| temp       | [`hw.temperature.limit`](core-metrics.md#hwtemperaturelimit)                                       | `Cel` | 0.001  |
| curr       | [`industrial.sensor.current.limit`](registry/industrial/metrics.md#industrialsensorcurrentlimit)   | `A`   | 0.001  |
| power      | [`industrial.sensor.power.limit`](registry/industrial/metrics.md#industrialsensorpowerlimit)       | `W`   | 1e-6   |
| humidity   | [`industrial.sensor.humidity.limit`](registry/industrial/metrics.md#industrialsensorhumiditylimit) | `1`   | 1e-5   |

| hwmon suffix  | `hw.limit_type` | Applies to                                |
| ------------- | --------------- | ----------------------------------------- |
| `_min`        | `low.degraded`  | in, fan, temp, curr, humidity             |
| `_max`        | `high.degraded` | in, temp, curr, power, humidity           |
| `_max` (fan)  | `max`           | fan                                       |
| `_lcrit`      | `low.critical`  | in, temp, curr                            |
| `_crit`       | `high.critical` | in, temp, curr, power                     |
| `_cap`        | `max`           | power                                     |
| `_lemergency` | not emitted     | in (no core value; see below)             |
| `_emergency`  | not emitted     | in, temp, curr (no core value; see below) |

`hw.limit_type` values are the members defined in core v1.42.0: `critical`,
`degraded`, `high.critical`, `high.degraded`, `low.critical`, `low.degraded`,
`max`, `throttled`, `turbo`. Core has no emergency level, and mapping
`_emergency` onto `high.critical` would collide with `_crit` on the same
channel, so emergency thresholds are not emitted. Fan `_max` uses `max`,
following the core examples for `hw.fan.speed.limit`. Power `_cap` is the
enforced ceiling, so it is `max`.

### Alarms

| hwmon attribute                                   | Metric                                  | `hw.state` |
| ------------------------------------------------- | --------------------------------------- | ---------- |
| `<type>Y_alarm`                                   | [`hw.status`](core-metrics.md#hwstatus) | `degraded` |
| `<type>Y_min_alarm`, `_max_alarm`, `_lcrit_alarm` | [`hw.status`](core-metrics.md#hwstatus) | `degraded` |
| `<type>Y_crit_alarm`                              | [`hw.status`](core-metrics.md#hwstatus) | `failed`   |
| `<type>Y_fault`                                   | [`hw.status`](core-metrics.md#hwstatus) | `failed`   |
| `intrusionY_alarm`                                | [`hw.status`](core-metrics.md#hwstatus) | `degraded` |

`hw.status` is an `updowncounter` with unit `1`: 1 while the state is active,
0 otherwise.

### Not emitted

- `_average`, `_lowest`, `_highest`, `_input_highest`, `_input_lowest`,
  `_average_highest`, `_average_lowest`: the chip's own statistics over an
  unknown window. The receiver computes its own (`industrial.sensor.statistic`).
  One exception: a `power` channel with no `powerY_input` is read from
  `powerY_average` (several drivers expose only that), and it is reported on
  `hw.power` like an input.
- `_hyst` thresholds, `_rated_min`, `_rated_max`, `_accuracy`, and
  configuration attributes (`_enable`, `_mode`, `_freq`, `_div`, `_pulses`,
  `_auto_point*`, `_beep`).

## Attributes

Defined in [`model/sensor/registry.yaml`](../model/sensor/registry.yaml), with
generated definitions in [`registry/industrial/`](registry/industrial/README.md#attributes):

- `industrial.sensor.subsystem`: `iio` or `hwmon`.
- `industrial.sensor.statistic`: `min`, `max`, `mean`, `rms`, `peak_to_peak`.
- `industrial.sensor.axis`: the IIO axis modifiers `x`, `y`, `z`, and the
  quaternion components `x`, `y`, `z`, `w`.
- `industrial.sensor.modifier`: any other `iio_modifier_names` string,
  verbatim (for example `ir`, `clear`, `co2`, `uv`, `pm2p5`,
  `apparent`, `from_north_true`, `sqrt(x^2+y^2+z^2)`).

The core attributes `hw.id` (required), `hw.name` and `hw.type` are on every
point, and `hw.sensor_location` (from the hwmon or IIO `label`) when the
channel has one.

`hw.type` follows the core rule (v1.42.0 `docs/hardware/common.md`): a
well-known value MUST be used when one applies, and a custom value MAY be used
otherwise. The receiver uses:

- the well-known value when one applies: `temperature` (temp), `voltage`
  (IIO voltage, hwmon in, `cpuY_vid`), `fan` (fan speed and target, and their
  limits), `enclosure` (intrusion);
- otherwise, for an `industrial.sensor.*` metric, the first segment of the
  metric name after `industrial.sensor.`, so a single snake_case word like
  the well-known values: for example `current`, `humidity`, `pwm`,
  `acceleration`, `mass_concentration`, and `rotation` for both
  `industrial.sensor.rotation` and `industrial.sensor.rotation.quaternion`;
- for the core metrics with no well-known value, `power` (`hw.power`) and
  `energy` (`hw.energy`).

A channel's `hw.type` is the same on all of its metrics: its measurement, its
`.limit` metric, `hw.status` and `industrial.sensor.samples`. So an hwmon
current channel has `hw.type` `current` on `industrial.sensor.current`,
`industrial.sensor.current.limit` and `hw.status`, and a power channel has
`power` on `hw.power` and `industrial.sensor.power.limit`.

### Core metrics that carry industrial attributes

Defined in
[`model/sensor/refinements.yaml`](../model/sensor/refinements.yaml), with
generated definitions in [core-metrics.md](core-metrics.md). The model
refines the core metrics with the attributes the receiver adds. When the
receiver emits `hw.voltage`, `hw.temperature`, `hw.fan.speed` and `hw.power`,
it adds `industrial.sensor.subsystem`, `industrial.sensor.statistic`, and, for
IIO, `industrial.sensor.axis` and `industrial.sensor.modifier` when the
channel has one. `hw.energy`, `hw.voltage.nominal`, the `hw.*.limit` metrics
and `hw.status` get `industrial.sensor.subsystem` only. The core voltage,
temperature and fan speed metrics don't have `hw.type`, so the model adds it to
them. The industrial
`.limit` metrics (`industrial.sensor.current.limit`,
`industrial.sensor.humidity.limit`, `industrial.sensor.power.limit`) come only
from hwmon, which has no axis or modifier, so they carry `hw.id`, `hw.name`,
`hw.type`, `hw.sensor_location`, `hw.limit_type` and
`industrial.sensor.subsystem`, and never `industrial.sensor.axis`,
`industrial.sensor.modifier` or `industrial.sensor.statistic`. This follows
the core pattern of qualifying one metric name with an attribute, as
`hw.<type>.limit` does with `hw.limit_type`.

## Sample counts

- `industrial.sensor.samples` (gauge, `{sample}`): samples taken per channel
  in the collection interval, the population behind each statistic.
- `industrial.sensor.samples.dropped` (counter, `{sample}`): samples lost to
  IIO buffer overruns during buffered capture.

## Unit decisions

- **Ratios use `1`, not `%`.** Core `docs/general/metrics.md` says
  utilization metrics (a fraction of a total) are dimensionless and SHOULD use
  `1`. Core v1.42.0 has 27 metrics with unit `1` (for example
  `hw.fan.speed_ratio`, `hw.battery.charge`, `system.memory.utilization`) and
  one with `%` (`go.config.gogc`, a configured setting, not a measurement).
  So relative humidity, position, coverage, concentration, activity, attention
  and PWM duty cycle are 0 to 1.
- **Non-prefixed UCUM units.** Core says instruments SHOULD use non-prefixed
  units, so millivolts become `V`, kilopascals `Pa`, nanofarads `F`, and
  micrograms per cubic meter `g/m3` (not `kg/m3`; `g` is the non-prefixed
  UCUM unit).
- **Magnetic field in tesla.** The kernel reports gauss; 1 G is 1e-4 T.
- **pH** uses the UCUM unit `[pH]`. UV index, chromaticity and quaternion
  components have no UCUM unit and use `1`.
