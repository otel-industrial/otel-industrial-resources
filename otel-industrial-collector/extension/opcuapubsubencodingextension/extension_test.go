// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package opcuapubsubencodingextension

import (
	"context"
	"testing"
	"time"

	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/encoding"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/extension/extensiontest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
)

func newExt(t *testing.T) *pubsubExtension {
	t.Helper()
	f := NewFactory()
	e, err := f.Create(context.Background(), extensiontest.NewNopSettings(f.Type()), f.CreateDefaultConfig())
	require.NoError(t, err)
	return e.(*pubsubExtension)
}

type point struct {
	attrs map[string]any
	dp    pmetric.NumberDataPoint
}

func points(m pmetric.Metrics) map[string][]point {
	out := map[string][]point{}
	for i := 0; i < m.ResourceMetrics().Len(); i++ {
		rm := m.ResourceMetrics().At(i)
		attrs := rm.Resource().Attributes().AsRaw()
		ms := rm.ScopeMetrics().At(0).Metrics()
		for k := 0; k < ms.Len(); k++ {
			out[ms.At(k).Name()] = append(out[ms.At(k).Name()], point{attrs, ms.At(k).Gauge().DataPoints().At(0)})
		}
	}
	return out
}

// networkMessage follows the OPC 10000-14 JSON NetworkMessage layout with a
// mix of raw values, reversible Variants and DataValues.
const networkMessage = `{
  "MessageId": "32235546-05d9-4fd7-97df-ea3ff3408574",
  "MessageType": "ua-data",
  "PublisherId": "press-line-1",
  "Messages": [
    {
      "DataSetWriterId": 7,
      "SequenceNumber": 224,
      "MessageType": "ua-keyframe",
      "Timestamp": "2026-12-15T10:00:00Z",
      "Payload": {
        "Temperature": 21.5,
        "Running": true,
        "Count": {"Type": 6, "Body": 42},
        "Pressure": {"Value": 1.25, "SourceTimestamp": "2026-12-15T09:59:59Z"},
        "Flow": {"Value": 9.0, "StatusCode": 2150891520},
        "Mode": "auto"
      }
    },
    {
      "DataSetWriterId": 8,
      "MessageType": "ua-deltaframe",
      "Payload": {"Speed": 1200}
    }
  ]
}`

func TestNetworkMessageMetrics(t *testing.T) {
	m, err := newExt(t).UnmarshalMetrics([]byte(networkMessage))
	require.NoError(t, err)
	got := points(m)

	require.Len(t, got["Temperature"], 1)
	temp := got["Temperature"][0]
	assert.Equal(t, map[string]any{
		"opcua.pubsub.publisher_id":      "press-line-1",
		"opcua.pubsub.dataset_writer_id": int64(7),
	}, temp.attrs)
	assert.InDelta(t, 21.5, temp.dp.DoubleValue(), 1e-9)
	ts, _ := time.Parse(time.RFC3339, "2026-12-15T10:00:00Z")
	assert.Equal(t, pcommon.NewTimestampFromTime(ts), temp.dp.Timestamp())

	assert.InDelta(t, 1.0, got["Running"][0].dp.DoubleValue(), 1e-9)
	assert.InDelta(t, 42.0, got["Count"][0].dp.DoubleValue(), 1e-9)

	src, _ := time.Parse(time.RFC3339, "2026-12-15T09:59:59Z")
	assert.InDelta(t, 1.25, got["Pressure"][0].dp.DoubleValue(), 1e-9)
	assert.Equal(t, pcommon.NewTimestampFromTime(src), got["Pressure"][0].dp.Timestamp())

	assert.NotContains(t, got, "Flow", "Bad status values are dropped")
	assert.NotContains(t, got, "Mode", "strings are not metrics")

	require.Len(t, got["Speed"], 1)
	assert.Equal(t, int64(8), got["Speed"][0].attrs["opcua.pubsub.dataset_writer_id"])
}

func TestSingleDataSetMessage(t *testing.T) {
	m, err := newExt(t).UnmarshalMetrics([]byte(`{"DataSetWriterId": 3, "Payload": {"Level": 0.5}}`))
	require.NoError(t, err)
	got := points(m)
	require.Len(t, got["Level"], 1)
	assert.Equal(t, map[string]any{"opcua.pubsub.dataset_writer_id": int64(3)}, got["Level"][0].attrs)
}

func TestStatusCodeObject(t *testing.T) {
	m, err := newExt(t).UnmarshalMetrics([]byte(`{"Payload": {
		"Good": {"Value": 1, "StatusCode": {"Code": 0}},
		"Bad": {"Value": 2, "StatusCode": {"Code": 2150891520, "Symbol": "Bad_NoCommunication"}}
	}}`))
	require.NoError(t, err)
	got := points(m)
	assert.Contains(t, got, "Good")
	assert.NotContains(t, got, "Bad")
}

func TestKeepAliveAndMetadataYieldNothing(t *testing.T) {
	for name, msg := range map[string]string{
		"keepalive": `{"MessageType": "ua-data", "Messages": [{"DataSetWriterId": 1, "MessageType": "ua-keepalive"}]}`,
		"metadata":  `{"MessageType": "ua-metadata", "PublisherId": "p", "MetaData": {"Name": "x"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			m, err := newExt(t).UnmarshalMetrics([]byte(msg))
			require.NoError(t, err)
			assert.Equal(t, 0, m.DataPointCount())
		})
	}
}

func TestLogs(t *testing.T) {
	ld, err := newExt(t).UnmarshalLogs([]byte(networkMessage))
	require.NoError(t, err)
	require.Equal(t, 2, ld.LogRecordCount())
	rl := ld.ResourceLogs().At(0)
	assert.Equal(t, "press-line-1", rl.Resource().Attributes().AsRaw()["opcua.pubsub.publisher_id"])
	lr := rl.ScopeLogs().At(0).LogRecords().At(0)
	body := lr.Body().Map().AsRaw()
	assert.Equal(t, "auto", body["Mode"])
	assert.Equal(t, "ua-keyframe", lr.Attributes().AsRaw()["opcua.pubsub.message_type"])
	assert.Equal(t, int64(224), lr.Attributes().AsRaw()["opcua.pubsub.sequence_number"])
}

func TestErrors(t *testing.T) {
	e := newExt(t)
	for name, msg := range map[string]string{
		"invalid json":      `{`,
		"not an object":     `[1, 2]`,
		"bad timestamp":     `{"Timestamp": "yesterday", "Payload": {"a": 1}}`,
		"payload not map":   `{"Payload": 5}`,
		"messages not list": `{"MessageType": "ua-data", "Messages": 5}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := e.UnmarshalMetrics([]byte(msg))
			assert.Error(t, err)
			_, err = e.UnmarshalLogs([]byte(msg))
			assert.Error(t, err)
		})
	}
}

func TestImplementsDecoderInterfaces(t *testing.T) {
	var e any = newExt(t)
	for name, ok := range map[string]bool{
		"logs message decoder":    is[encoding.LogsMessageDecoderExtension](e),
		"metrics message decoder": is[encoding.MetricsMessageDecoderExtension](e),
		"logs unmarshaler":        is[encoding.LogsUnmarshalerExtension](e),
		"metrics unmarshaler":     is[encoding.MetricsUnmarshalerExtension](e),
	} {
		assert.True(t, ok, name)
	}
}

func is[T any](v any) bool {
	_, ok := v.(T)
	return ok
}

func TestMessageDecodersMatchUnmarshalers(t *testing.T) {
	e := newExt(t)
	m, err := e.DecodeMetrics(context.Background(), []byte(networkMessage))
	require.NoError(t, err)
	want, err := e.UnmarshalMetrics([]byte(networkMessage))
	require.NoError(t, err)
	assert.Equal(t, want.DataPointCount(), m.DataPointCount())

	ld, err := e.DecodeLogs(context.Background(), []byte(networkMessage))
	require.NoError(t, err)
	assert.Equal(t, 2, ld.LogRecordCount())
}
