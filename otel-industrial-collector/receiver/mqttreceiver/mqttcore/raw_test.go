// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package mqttcore

import (
	"context"
	"testing"
	"time"

	"github.com/eclipse/paho.golang/paho"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/receiver/receivertest"
)

// startRaw starts a broker-mode receiver with no decoder or encoding
// extension, and returns a connected publisher.
func startRaw(t *testing.T, encoding string) (*consumertest.LogsSink, *paho.Client) {
	t.Helper()
	cfg := createDefaultConfig().(*Config)
	cfg.Mode = ModeBroker
	cfg.Broker.AddrConfig.Endpoint = freePort(t)
	cfg.Topics = []string{"plant/#"}
	cfg.Encoding = encoding
	require.NoError(t, cfg.Validate())
	sink := &consumertest.LogsSink{}
	f := NewFactoryWithOptions()
	r, err := f.CreateLogs(context.Background(), receivertest.NewNopSettings(f.Type()), cfg, sink)
	require.NoError(t, err)
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() { require.NoError(t, r.Shutdown(context.Background())) })
	c := connectClient(t, cfg.Broker.AddrConfig.Endpoint, "edge-1")
	t.Cleanup(func() { _ = c.Disconnect(&paho.Disconnect{}) })
	return sink, c
}

func publishRaw(t *testing.T, c *paho.Client, p *paho.Publish) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := c.Publish(ctx, p)
	require.NoError(t, err)
}

func records(sink *consumertest.LogsSink) []plog.LogRecord {
	var out []plog.LogRecord
	for _, ld := range sink.AllLogs() {
		for i := 0; i < ld.ResourceLogs().Len(); i++ {
			sls := ld.ResourceLogs().At(i).ScopeLogs()
			for j := 0; j < sls.Len(); j++ {
				lrs := sls.At(j).LogRecords()
				for k := 0; k < lrs.Len(); k++ {
					out = append(out, lrs.At(k))
				}
			}
		}
	}
	return out
}

func oneRecord(t *testing.T, sink *consumertest.LogsSink) plog.LogRecord {
	t.Helper()
	require.Eventually(t, func() bool { return len(records(sink)) > 0 }, 5*time.Second, 10*time.Millisecond)
	recs := records(sink)
	require.Len(t, recs, 1)
	return recs[0]
}

func TestRawBodyIsTheDecodedString(t *testing.T) {
	sink, c := startRaw(t, "")
	publishRaw(t, c, &paho.Publish{Topic: "plant/line1/log", QoS: 1, Payload: []byte("pump started: 21°C")})
	lr := oneRecord(t, sink)
	assert.Equal(t, pcommon.ValueTypeStr, lr.Body().Type())
	assert.Equal(t, "pump started: 21°C", lr.Body().Str())
	assert.NotZero(t, lr.ObservedTimestamp())
}

func TestRawUTF8ReplacesInvalidBytes(t *testing.T) {
	sink, c := startRaw(t, "utf-8")
	publishRaw(t, c, &paho.Publish{Topic: "plant/x", QoS: 1, Payload: []byte{'a', 0xff, 'b'}})
	assert.Equal(t, "a�b", oneRecord(t, sink).Body().Str())
}

// tcplog, which this follows, keeps the nop body a string holding the
// payload bytes unchanged.
func TestRawNopKeepsBytesUnchanged(t *testing.T) {
	sink, c := startRaw(t, "nop")
	payload := []byte{'a', 0xff, 'b'}
	publishRaw(t, c, &paho.Publish{Topic: "plant/x", QoS: 1, Payload: payload})
	lr := oneRecord(t, sink)
	assert.Equal(t, pcommon.ValueTypeStr, lr.Body().Type())
	assert.Equal(t, payload, []byte(lr.Body().Str()))
}

func TestRawDecodesOtherCharsets(t *testing.T) {
	sink, c := startRaw(t, "utf-16le")
	publishRaw(t, c, &paho.Publish{Topic: "plant/x", QoS: 1, Payload: []byte{'h', 0, 'i', 0}})
	assert.Equal(t, "hi", oneRecord(t, sink).Body().Str())
}

func TestRawKeepsOneRecordPerMessage(t *testing.T) {
	sink, c := startRaw(t, "")
	publishRaw(t, c, &paho.Publish{Topic: "plant/x", QoS: 1, Payload: []byte("line one\nline two\n")})
	assert.Equal(t, "line one\nline two\n", oneRecord(t, sink).Body().Str())
}

func TestRawRecordCarriesMessageMetadata(t *testing.T) {
	sink, c := startRaw(t, "")
	publishRaw(t, c, &paho.Publish{
		Topic: "plant/line1/log", QoS: 1, Retain: true, Payload: []byte("x"),
		Properties: &paho.PublishProperties{
			ContentType: "text/plain",
			User:        paho.UserProperties{{Key: "unit", Value: "C"}, {Key: "unit", Value: "F"}, {Key: "site", Value: "det"}},
		},
	})
	assert.Equal(t, map[string]any{
		"mqtt.topic":              "plant/line1/log",
		"mqtt.qos":                int64(1),
		"mqtt.retain":             true,
		"mqtt.client_id":          "edge-1",
		"mqtt.content_type":       "text/plain",
		"mqtt.user_property.unit": []any{"C", "F"},
		"mqtt.user_property.site": "det",
	}, oneRecord(t, sink).Attributes().AsRaw())
}

func TestEncodingNamesAreCharsetsOrExtensionIDs(t *testing.T) {
	err := validConfig(func(c *Config) { c.Encoding = "no-such-charset" }).Validate()
	assert.ErrorContains(t, err, "neither a known charset nor an extension ID")

	cfg := validConfig(func(c *Config) { c.Encoding = "nosuchcharset" })
	require.NoError(t, cfg.Validate())
	f := NewFactoryWithOptions()
	r, err := f.CreateLogs(context.Background(), receivertest.NewNopSettings(f.Type()), cfg, consumertest.NewNop())
	require.NoError(t, err, "a name that is not a charset is an encoding extension ID")
	assert.ErrorContains(t, r.Start(context.Background(), componenttest.NewNopHost()), "not found")
	require.NoError(t, r.Shutdown(context.Background()))
}
