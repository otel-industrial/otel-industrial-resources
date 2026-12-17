# Sparkplug A Encoding Extension

Decodes Sparkplug A MQTT messages for the MQTT receiver
(`encoding: sparkplug_a_encoding`, with `topics: ["spAv1.0/#"]`).

Sparkplug A carries the Eclipse Kura payload. Each message names its metrics,
so decoding needs no state from earlier messages, and this is an encoding
extension rather than a stateful decoder.

BIRTH and DATA messages become gauges: double and float values as doubles,
int64, int32 and boolean values as integers. String and bytes metrics, the
payload position and the payload body are skipped. The topic
(`spAv1.0/<group_id>/<type>/<edge_node_id>[/<device_id>]`) sets the `group_id`,
`edgenode_id` and `device_id` resource attributes, as the Sparkplug B decoder
does. DEATH and CMD messages produce no telemetry.

Used through a receiver that passes no message metadata, the extension still
decodes the payload but sets no resource attributes.

## License

This module is licensed under the [Apache License 2.0](LICENSE), except for
the [`kura`](kura) directory: the Eclipse Kura payload definition
(`kurapayload.proto`, unmodified) and the Go code generated from it are under
the [Eclipse Public License 2.0](LICENSE.EPL-2.0). See
[`kura/NOTICE`](kura/NOTICE) for the source repository and commit.

The extension cannot decode anything without the Kura code, so the whole
module carries EPL-2.0 code. A distribution that must not include EPL-2.0 code
leaves this extension out. Both license files are at the module root so that
license scanners such as lichen, which read only the module root, see both.
