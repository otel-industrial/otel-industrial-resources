// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package opcuapubsubencodingextension

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/encoding"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
)

// Attribute names are provisional until the OTel Industrial OPC UA semantic
// conventions are written.
const (
	attrPublisherID     = "opcua.pubsub.publisher_id"
	attrDataSetWriterID = "opcua.pubsub.dataset_writer_id"
	attrMessageType     = "opcua.pubsub.message_type"
	attrSequenceNumber  = "opcua.pubsub.sequence_number"

	scopeName = "github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/extension/opcuapubsubencodingextension"

	// statusSeverityBad is the severity bit of an OPC UA StatusCode.
	statusSeverityBad = 0x80000000
)

type pubsubExtension struct {
	component.StartFunc
	component.ShutdownFunc
}

// dataSetMessage is one DataSetMessage with the NetworkMessage fields that
// apply to it.
type dataSetMessage struct {
	publisherID string
	writerID    *json.Number
	messageType string
	sequence    *json.Number
	timestamp   pcommon.Timestamp
	payload     map[string]any
}

// DecodeMetrics decodes one message. PubSub JSON messages identify their
// publisher, so the message metadata is not needed.
func (e *pubsubExtension) DecodeMetrics(_ context.Context, buf []byte, opts ...encoding.MessageDecodeOption) (pmetric.Metrics, error) {
	if _, err := encoding.NewDecodeConfig(opts...); err != nil {
		return pmetric.Metrics{}, err
	}
	return e.UnmarshalMetrics(buf)
}

// DecodeLogs decodes one message, as DecodeMetrics does.
func (e *pubsubExtension) DecodeLogs(_ context.Context, buf []byte, opts ...encoding.MessageDecodeOption) (plog.Logs, error) {
	if _, err := encoding.NewDecodeConfig(opts...); err != nil {
		return plog.Logs{}, err
	}
	return e.UnmarshalLogs(buf)
}

// UnmarshalMetrics turns numeric and boolean DataSet fields into gauges.
// Fields with a Bad status are dropped.
func (*pubsubExtension) UnmarshalMetrics(buf []byte) (pmetric.Metrics, error) {
	msgs, err := parse(buf)
	if err != nil {
		return pmetric.Metrics{}, err
	}
	m := pmetric.NewMetrics()
	for _, dsm := range msgs {
		rm := m.ResourceMetrics().AppendEmpty()
		dsm.resource(rm.Resource())
		sm := rm.ScopeMetrics().AppendEmpty()
		sm.Scope().SetName(scopeName)
		for _, name := range sortedKeys(dsm.payload) {
			val, ts, ok := field(dsm.payload[name])
			if !ok {
				continue
			}
			f, ok := number(val)
			if !ok {
				continue
			}
			g := sm.Metrics().AppendEmpty()
			g.SetName(name)
			dp := g.SetEmptyGauge().DataPoints().AppendEmpty()
			dp.SetDoubleValue(f)
			dp.SetTimestamp(dsm.timestamp)
			if ts != 0 {
				dp.SetTimestamp(ts)
			}
		}
	}
	return m, nil
}

// UnmarshalLogs turns each DataSetMessage into one log record whose body is
// the DataSet payload.
func (*pubsubExtension) UnmarshalLogs(buf []byte) (plog.Logs, error) {
	msgs, err := parse(buf)
	if err != nil {
		return plog.Logs{}, err
	}
	ld := plog.NewLogs()
	for _, dsm := range msgs {
		rl := ld.ResourceLogs().AppendEmpty()
		dsm.resource(rl.Resource())
		sl := rl.ScopeLogs().AppendEmpty()
		sl.Scope().SetName(scopeName)
		lr := sl.LogRecords().AppendEmpty()
		lr.SetTimestamp(dsm.timestamp)
		lr.SetObservedTimestamp(pcommon.NewTimestampFromTime(time.Now()))
		if dsm.messageType != "" {
			lr.Attributes().PutStr(attrMessageType, dsm.messageType)
		}
		if dsm.sequence != nil {
			if i, err := dsm.sequence.Int64(); err == nil {
				lr.Attributes().PutInt(attrSequenceNumber, i)
			}
		}
		if err := lr.Body().SetEmptyMap().FromRaw(plain(dsm.payload).(map[string]any)); err != nil {
			return plog.Logs{}, err
		}
	}
	return ld, nil
}

func (d dataSetMessage) resource(res pcommon.Resource) {
	if d.publisherID != "" {
		res.Attributes().PutStr(attrPublisherID, d.publisherID)
	}
	if d.writerID != nil {
		if i, err := d.writerID.Int64(); err == nil {
			res.Attributes().PutInt(attrDataSetWriterID, i)
		}
	}
}

// parse accepts a JSON NetworkMessage, a single DataSetMessage, or an array
// of DataSetMessages, and returns the DataSetMessages that carry data.
func parse(buf []byte) ([]dataSetMessage, error) {
	var v any
	dec := json.NewDecoder(bytes.NewReader(buf))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("decode OPC UA PubSub JSON: %w", err)
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("OPC UA PubSub JSON message is not an object")
	}

	if _, isNetwork := obj["Messages"]; !isNetwork {
		// A lone DataSetMessage. ua-metadata, ua-status and other messages
		// without a Payload carry no data.
		dsm, keep, err := dataSet(obj, "")
		if err != nil || !keep {
			return nil, err
		}
		return []dataSetMessage{dsm}, nil
	}

	list, ok := obj["Messages"].([]any)
	if !ok {
		return nil, errors.New("Messages is not an array")
	}
	publisher := str(obj["PublisherId"])
	var out []dataSetMessage
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, errors.New("DataSetMessage is not an object")
		}
		dsm, keep, err := dataSet(m, publisher)
		if err != nil {
			return nil, err
		}
		if keep {
			out = append(out, dsm)
		}
	}
	return out, nil
}

func dataSet(m map[string]any, publisher string) (dataSetMessage, bool, error) {
	dsm := dataSetMessage{
		publisherID: publisher,
		messageType: str(m["MessageType"]),
		timestamp:   pcommon.NewTimestampFromTime(time.Now()),
	}
	if p := str(m["PublisherId"]); p != "" {
		dsm.publisherID = p
	}
	if n, ok := m["DataSetWriterId"].(json.Number); ok {
		dsm.writerID = &n
	}
	if n, ok := m["SequenceNumber"].(json.Number); ok {
		dsm.sequence = &n
	}
	if raw, ok := m["Timestamp"]; ok {
		ts, err := timestamp(raw)
		if err != nil {
			return dsm, false, err
		}
		dsm.timestamp = ts
	}
	if dsm.messageType == "ua-keepalive" {
		return dsm, false, nil
	}
	raw, ok := m["Payload"]
	if !ok {
		return dsm, false, nil
	}
	payload, ok := raw.(map[string]any)
	if !ok {
		return dsm, false, errors.New("DataSetMessage Payload is not an object")
	}
	dsm.payload = payload
	return dsm, true, nil
}

// field unwraps a DataSet field that may be a raw value, a reversible Variant
// ({"Type": n, "Body": v} or {"UaType": n, "Value": v}) or a DataValue
// ({"Value": v, "StatusCode": s, "SourceTimestamp": t}). It reports false
// for a Bad status.
func field(v any) (any, pcommon.Timestamp, bool) {
	obj, ok := v.(map[string]any)
	if !ok {
		return v, 0, true
	}
	if body, ok := obj["Body"]; ok {
		return body, 0, true
	}
	val, ok := obj["Value"]
	if !ok {
		return v, 0, true
	}
	if code, ok := statusCode(obj["StatusCode"]); ok && code&statusSeverityBad != 0 {
		return nil, 0, false
	}
	var ts pcommon.Timestamp
	if raw, ok := obj["SourceTimestamp"]; ok {
		ts, _ = timestamp(raw)
	}
	return val, ts, true
}

func statusCode(v any) (uint32, bool) {
	if obj, ok := v.(map[string]any); ok {
		v = obj["Code"]
	}
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil {
		return 0, false
	}
	return uint32(i), true
}

func timestamp(v any) (pcommon.Timestamp, error) {
	s, ok := v.(string)
	if !ok {
		return 0, errors.New("Timestamp is not a string")
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0, fmt.Errorf("Timestamp: %w", err)
	}
	return pcommon.NewTimestampFromTime(t), nil
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// plain converts json.Number values so pcommon can store them.
func plain(v any) any {
	switch x := v.(type) {
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i
		}
		f, _ := x.Float64()
		return f
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = plain(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = plain(e)
		}
		return out
	}
	return v
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	}
	return ""
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
