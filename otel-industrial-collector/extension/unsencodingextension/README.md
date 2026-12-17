# UNS Encoding Extension

Decodes Unified Namespace (UNS) MQTT messages for the MQTT receiver
(`encoding: uns_encoding`). The MQTT topic carries the ISA-95 hierarchy and
the payload is JSON.

The leading topic levels become resource attributes named
`industrial.facility.<level>`. The remaining levels, joined with `.`, form the
tag name. With the default levels, `acme/detroit/press/line1/cell3/motor/current`
gives `industrial.facility.enterprise=acme` through
`industrial.facility.cell=cell3` and the tag `motor.current`. These attribute
names are provisional until the OTel Industrial semantic conventions settle.

Metrics: a numeric or boolean payload, or `{"value": ..., "timestamp_ms": ...}`,
becomes one gauge named after the tag. Any other object becomes one gauge per
numeric or boolean field, named `<tag>.<field>`.

Logs: a JSON object or array becomes the structured body; any other payload
becomes a string body. The tag is in the `uns.tag` attribute.

The extension implements the contrib message decoder interfaces and reads the
topic from the `mqtt.topic` message metadata key, so it works only with a
receiver that passes message metadata (the MQTT receiver does).

```yaml
extensions:
  uns_encoding:
    levels: [enterprise, site, area, line, cell]
```
