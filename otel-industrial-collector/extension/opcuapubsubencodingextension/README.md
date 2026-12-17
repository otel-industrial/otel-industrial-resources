# OPC UA PubSub JSON Encoding Extension

Decodes OPC UA PubSub messages in the JSON encoding (OPC 10000-14) for any
receiver that uses encoding extensions, such as the MQTT receiver
(`encoding: opcua_pubsub_json_encoding`).

It accepts a JSON NetworkMessage, a single DataSetMessage, or an array of
DataSetMessages. DataSet fields may be raw values, reversible Variants or
DataValues.

- Metrics: each numeric or boolean field becomes a gauge named after the field.
  A field with a Bad StatusCode is dropped. The DataValue `SourceTimestamp`
  wins over the DataSetMessage `Timestamp`.
- Logs: each DataSetMessage becomes one log record whose body is the payload.

Keep-alive and metadata messages produce no telemetry. The UADP binary
encoding needs DataSetMetaData from earlier messages to decode, so it would be
a stateful decoder in the MQTT receiver; it is not implemented.

Resource attributes `opcua.pubsub.publisher_id` and
`opcua.pubsub.dataset_writer_id` and log attributes `opcua.pubsub.message_type`
and `opcua.pubsub.sequence_number` are provisional until the OTel Industrial
OPC UA semantic conventions are written.
