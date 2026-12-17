// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package sparkplugaencodingextension

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/encoding"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"google.golang.org/protobuf/proto"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/extension/sparkplugaencodingextension/kura"
)

// Sparkplug A carries the Eclipse Kura payload. Every message names its
// metrics, so decoding needs no state from earlier messages.
const (
	topicPrefix = "spAv1.0"
	scopeName   = "github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/extension/sparkplugaencodingextension"
)

// topicKey is the message metadata key that carries the MQTT topic. The MQTT
// receiver sets it.
const topicKey = "mqtt.topic"

// messageTopic returns the MQTT topic from the message decode options, or "".
func messageTopic(opts []encoding.MessageDecodeOption) (string, error) {
	cfg, err := encoding.NewDecodeConfig(opts...)
	if err != nil {
		return "", err
	}
	if v := cfg.MessageMetadata.Get(topicKey); len(v) > 0 {
		return v[0], nil
	}
	return "", nil
}

type sparkplugAExtension struct {
	component.StartFunc
	component.ShutdownFunc
}

// DecodeMetrics decodes BIRTH and DATA messages into gauges. The topic sets
// the group_id, edgenode_id and device_id resource attributes, matching the
// Sparkplug B decoder. DEATH and CMD messages carry no telemetry.
func (*sparkplugAExtension) DecodeMetrics(_ context.Context, payload []byte, opts ...encoding.MessageDecodeOption) (pmetric.Metrics, error) {
	topic, err := messageTopic(opts)
	if err != nil {
		return pmetric.Metrics{}, err
	}
	parts := strings.Split(topic, "/")
	if len(parts) < 4 || len(parts) > 5 || parts[0] != topicPrefix {
		return pmetric.Metrics{}, fmt.Errorf("not a Sparkplug A topic: %q", topic)
	}
	switch parts[2] {
	case "NBIRTH", "NDATA", "DBIRTH", "DDATA":
	case "NDEATH", "DDEATH", "NCMD", "DCMD":
		return pmetric.NewMetrics(), nil
	default:
		return pmetric.Metrics{}, fmt.Errorf("unknown Sparkplug A message type %q", parts[2])
	}
	m, err := decode(payload)
	if err != nil {
		return pmetric.Metrics{}, err
	}
	attrs := m.ResourceMetrics().At(0).Resource().Attributes()
	attrs.PutStr("group_id", parts[1])
	attrs.PutStr("edgenode_id", parts[3])
	if len(parts) == 5 {
		attrs.PutStr("device_id", parts[4])
	}
	return m, nil
}

// UnmarshalMetrics decodes a payload without its topic, for receivers that
// pass no message metadata. The result has no resource attributes.
func (*sparkplugAExtension) UnmarshalMetrics(payload []byte) (pmetric.Metrics, error) {
	return decode(payload)
}

func decode(b []byte) (pmetric.Metrics, error) {
	var p kura.KuraPayload
	if err := proto.Unmarshal(b, &p); err != nil {
		return pmetric.Metrics{}, fmt.Errorf("decode Kura payload: %w", err)
	}
	ts := pcommon.NewTimestampFromTime(time.Now())
	if p.Timestamp != nil {
		ts = pcommon.NewTimestampFromTime(time.UnixMilli(p.GetTimestamp()))
	}

	m := pmetric.NewMetrics()
	sm := m.ResourceMetrics().AppendEmpty().ScopeMetrics().AppendEmpty()
	sm.Scope().SetName(scopeName)
	for _, km := range p.GetMetric() {
		addMetric(sm.Metrics(), km, ts)
	}
	return m, nil
}

// addMetric appends one KuraMetric as a gauge. String and bytes values, and
// metrics without a value, are skipped.
func addMetric(ms pmetric.MetricSlice, km *kura.KuraPayload_KuraMetric, ts pcommon.Timestamp) {
	dp := pmetric.NewNumberDataPoint()
	switch {
	case km.DoubleValue != nil:
		dp.SetDoubleValue(km.GetDoubleValue())
	case km.FloatValue != nil:
		dp.SetDoubleValue(float64(km.GetFloatValue()))
	case km.LongValue != nil:
		dp.SetIntValue(km.GetLongValue())
	case km.IntValue != nil:
		dp.SetIntValue(int64(km.GetIntValue()))
	case km.BoolValue != nil:
		if km.GetBoolValue() {
			dp.SetIntValue(1)
		} else {
			dp.SetIntValue(0)
		}
	default:
		return
	}
	dp.SetTimestamp(ts)
	g := ms.AppendEmpty()
	g.SetName(km.GetName())
	dp.MoveTo(g.SetEmptyGauge().DataPoints().AppendEmpty())
}
