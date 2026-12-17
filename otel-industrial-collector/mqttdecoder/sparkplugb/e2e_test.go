// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package sparkplugb_test

import (
	"context"
	"net"
	"testing"
	"time"

	pahomqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/receiver/receivertest"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/mqttdecoder/sparkplugb"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/mqttdecoder/sparkplugb/sparkplug"
	sparkproto "github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/mqttdecoder/sparkplugb/sparkplug/proto"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/mqttdecoder/sparkplugb/sparkplug/sparkplugclient"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore"
)

func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())
	return addr
}

func connectEdge(t *testing.T, addr, id string) sparkplugclient.Client {
	t.Helper()
	opts := sparkplugclient.NewOptions()
	opts.AddBroker("tcp://" + addr).SetClientID(id).SetCleanSession(true).
		SetConnectionLostHandler(func(_ pahomqtt.Client, err error) { t.Logf("connection lost: %v", err) })
	c := sparkplugclient.NewClient(opts)
	var token pahomqtt.Token
	require.Eventually(t, func() bool {
		token = c.Connect()
		return token.WaitTimeout(time.Second) && token.Error() == nil
	}, 5*time.Second, 50*time.Millisecond)
	return c
}

// TestBrokerModeSparkplugEndToEnd is the contributed receiver's end-to-end
// test: an edge node publishes NBIRTH, DBIRTH and DDATA to the embedded
// broker and the flushed snapshot carries the latest value.
func TestBrokerModeSparkplugEndToEnd(t *testing.T) {
	addr := freePort(t)
	sink := &consumertest.MetricsSink{}
	f := mqttcore.NewFactoryWithOptions(mqttcore.WithAdditionalDecoders(sparkplugb.NewFactory()))
	cfg := f.CreateDefaultConfig().(*mqttcore.Config)
	cfg.Mode = mqttcore.ModeBroker
	cfg.Broker.AddrConfig.Endpoint = addr
	cfg.Decoder = &mqttcore.DecoderConfig{Type: "sparkplug_b", Config: map[string]any{
		"host_id":        "test-host",
		"flush_interval": "50ms",
	}}
	require.NoError(t, cfg.Validate())
	r, err := f.CreateMetrics(context.Background(), receivertest.NewNopSettings(f.Type()), cfg, sink)
	require.NoError(t, err)
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	defer func() { require.NoError(t, r.Shutdown(context.Background())) }()

	c := connectEdge(t, addr, "test-edge-node")
	defer c.Disconnect(250)

	now := uint64(time.Now().UnixMilli())
	publishSp := func(topic sparkplug.Topic, p *sparkproto.Payload) {
		token := c.PublishSparkplug(topic, 1, false, p)
		require.True(t, token.WaitTimeout(5*time.Second))
		require.NoError(t, token.Error())
	}
	publishSp(sparkplug.NewTopic("testgroup", sparkplug.NBIRTH, "testnode", ""), &sparkproto.Payload{
		Timestamp: &now, Seq: u64(0),
		Metrics: []*sparkproto.Payload_Metric{
			{Name: str("bdSeq"), Timestamp: &now, Value: &sparkproto.Payload_Metric_IntValue{IntValue: 0}},
		},
	})
	publishSp(sparkplug.NewTopic("testgroup", sparkplug.DBIRTH, "testnode", "testdevice"), &sparkproto.Payload{
		Timestamp: &now, Seq: u64(1),
		Metrics: []*sparkproto.Payload_Metric{
			{Name: str("temperature"), Timestamp: &now, Value: &sparkproto.Payload_Metric_FloatValue{FloatValue: 25.0}},
		},
	})
	later := now + 1
	publishSp(sparkplug.NewTopic("testgroup", sparkplug.DDATA, "testnode", "testdevice"), &sparkproto.Payload{
		Timestamp: &later, Seq: u64(2),
		Metrics: []*sparkproto.Payload_Metric{
			{Name: str("temperature"), Timestamp: &later, Value: &sparkproto.Payload_Metric_FloatValue{FloatValue: 26.5}},
		},
	})

	require.Eventually(t, func() bool {
		for _, md := range sink.AllMetrics() {
			for i := 0; i < md.ResourceMetrics().Len(); i++ {
				rm := md.ResourceMetrics().At(i)
				did, ok := rm.Resource().Attributes().Get("device_id")
				if !ok || did.Str() != "testdevice" {
					continue
				}
				ms := rm.ScopeMetrics().At(0).Metrics()
				for k := 0; k < ms.Len(); k++ {
					if ms.At(k).Name() == "temperature" && ms.At(k).Gauge().DataPoints().At(0).DoubleValue() == 26.5 {
						return true
					}
				}
			}
		}
		return false
	}, 5*time.Second, 20*time.Millisecond)
}

func u64(v uint64) *uint64 { return &v }
func str(s string) *string { return &s }
