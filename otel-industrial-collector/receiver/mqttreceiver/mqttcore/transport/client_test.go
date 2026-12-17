package transport

import (
	"context"
	"errors"
	"fmt"
	"github.com/eclipse/paho.golang/paho"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/mochi-mqtt/server/v2/packets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// externalBroker starts a plain MQTT broker that stands in for EMQX or any
// other broker the client transport subscribes to.
func externalBroker(t *testing.T) (*mqtt.Server, string) {
	t.Helper()
	addr := freeAddr(t)
	s := mqtt.New(&mqtt.Options{InlineClient: true})
	require.NoError(t, s.AddHook(new(auth.AllowHook), nil))
	require.NoError(t, s.AddListener(listeners.NewTCP(listeners.Config{ID: "t", Address: addr})))
	go func() { _ = s.Serve() }()
	t.Cleanup(func() { _ = s.Close() })
	return s, addr
}

func startClient(t *testing.T, addr string, settings ClientSettings, filters []string, h Handler) *clientTransport {
	t.Helper()
	settings.ServerURL = "mqtt://" + addr
	if settings.ClientID == "" {
		settings.ClientID = "otelcol"
	}
	settings.Logger = zap.NewNop()
	tr := NewClient(settings)
	require.NoError(t, tr.Start(context.Background(), filters, h))
	t.Cleanup(func() { require.NoError(t, tr.Shutdown(context.Background())) })
	return tr.(*clientTransport)
}

// publishUntil publishes from the external broker until cond holds, since the
// subscription is made asynchronously after the connection comes up.
func waitSubscribed(t *testing.T, s *mqtt.Server, topic string, rec *recorder) {
	t.Helper()
	require.Eventually(t, func() bool {
		_ = s.Publish(topic, []byte("probe"), false, 1)
		return rec.count() > 0
	}, 5*time.Second, 50*time.Millisecond)
}

func TestClientReceivesMatchingMessages(t *testing.T) {
	s, addr := externalBroker(t)
	rec := &recorder{}
	startClient(t, addr, ClientSettings{}, []string{"plant/#"}, rec.handle)
	waitSubscribed(t, s, "plant/probe", rec)

	require.NoError(t, s.Publish("other/x", []byte("no"), false, 1))
	require.NoError(t, s.Publish("plant/line1/temp", []byte("21.5"), false, 1))

	require.Eventually(t, func() bool { return len(rec.withTopic("plant/line1/temp")) == 1 }, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, []byte("21.5"), rec.withTopic("plant/line1/temp")[0].Payload)
	assert.Empty(t, rec.withTopic("other/x"))
}

func TestClientCopiesMessageProperties(t *testing.T) {
	s, addr := externalBroker(t)
	rec := &recorder{}
	startClient(t, addr, ClientSettings{}, []string{"plant/#"}, rec.handle)
	waitSubscribed(t, s, "plant/probe", rec)

	pk := packets.Packet{
		FixedHeader: packets.FixedHeader{Type: packets.Publish, Qos: 1},
		PacketID:    7,
		TopicName:   "plant/a",
		Payload:     []byte("{}"),
		Properties: packets.Properties{
			ContentType: "application/json",
			User:        []packets.UserProperty{{Key: "unit", Val: "C"}},
		},
	}
	require.NoError(t, s.InjectPacket(s.Clients.GetAll()["inline"], pk))

	require.Eventually(t, func() bool { return len(rec.withTopic("plant/a")) == 1 }, 5*time.Second, 10*time.Millisecond)
	m := rec.withTopic("plant/a")[0]
	assert.Equal(t, "application/json", m.ContentType)
	assert.Equal(t, map[string][]string{"unit": {"C"}}, m.UserProperties)
	assert.Equal(t, byte(1), m.QoS)
	assert.False(t, m.Retain)
}

func TestClientReportsRetainedMessages(t *testing.T) {
	s, addr := externalBroker(t)
	require.NoError(t, s.Publish("plant/state", []byte("on"), true, 1))
	rec := &recorder{}
	startClient(t, addr, ClientSettings{}, []string{"plant/#"}, rec.handle)

	require.Eventually(t, func() bool { return len(rec.withTopic("plant/state")) == 1 }, 5*time.Second, 10*time.Millisecond)
	assert.True(t, rec.withTopic("plant/state")[0].Retain)
}

func TestClientRedeliversUnacknowledgedMessageAfterReconnect(t *testing.T) {
	s, addr := externalBroker(t)
	var calls atomic.Int32
	var accepted atomic.Int32
	probe := &recorder{}
	h := func(ctx context.Context, m Message) error {
		if m.Topic == "plant/probe" {
			return probe.handle(ctx, m)
		}
		if calls.Add(1) == 1 {
			return errors.New("pipeline full")
		}
		accepted.Add(1)
		return nil
	}
	tr := startClient(t, addr, ClientSettings{ClientID: "otelcol-a", SessionExpiry: time.Minute}, []string{"plant/#"}, h)
	waitSubscribed(t, s, "plant/probe", probe)

	require.NoError(t, s.Publish("plant/a", []byte("v"), false, 1))
	require.Eventually(t, func() bool { return calls.Load() == 1 }, 5*time.Second, 10*time.Millisecond)
	require.Never(t, func() bool { return calls.Load() > 1 }, 300*time.Millisecond, 20*time.Millisecond)

	tr.dropConnectionForTest()

	require.Eventually(t, func() bool { return accepted.Load() == 1 }, 10*time.Second, 20*time.Millisecond)
}

func TestClientSharedSubscriptionSplitsMessages(t *testing.T) {
	s, addr := externalBroker(t)
	var mu sync.Mutex
	seen := map[string]int{}
	perClient := map[string]int{}
	handler := func(name string) Handler {
		return func(_ context.Context, m Message) error {
			if m.Topic != "plant/data" {
				return nil
			}
			mu.Lock()
			defer mu.Unlock()
			seen[string(m.Payload)]++
			perClient[name]++
			return nil
		}
	}
	probeA, probeB := &recorder{}, &recorder{}
	ha, hb := handler("a"), handler("b")
	startClient(t, addr, ClientSettings{ClientID: "a", SharedGroup: "otel"}, []string{"plant/#"}, func(ctx context.Context, m Message) error {
		_ = probeA.handle(ctx, m)
		return ha(ctx, m)
	})
	startClient(t, addr, ClientSettings{ClientID: "b", SharedGroup: "otel"}, []string{"plant/#"}, func(ctx context.Context, m Message) error {
		_ = probeB.handle(ctx, m)
		return hb(ctx, m)
	})
	require.Eventually(t, func() bool {
		_ = s.Publish("plant/probe", []byte("p"), false, 1)
		return probeA.count() > 0 && probeB.count() > 0
	}, 5*time.Second, 20*time.Millisecond)

	const n = 40
	for i := 0; i < n; i++ {
		require.NoError(t, s.Publish("plant/data", []byte(fmt.Sprint(i)), false, 1))
	}
	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(seen) == n
	}, 5*time.Second, 10*time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	for k, v := range seen {
		assert.Equal(t, 1, v, "message %s delivered more than once", k)
	}
	assert.Less(t, perClient["a"], n)
	assert.Less(t, perClient["b"], n)
}

func TestClientPublish(t *testing.T) {
	s, addr := externalBroker(t)
	got := make(chan string, 1)
	require.NoError(t, s.Subscribe("STATE/#", 1, func(_ *mqtt.Client, _ packets.Subscription, pk packets.Packet) {
		select {
		case got <- string(pk.Payload):
		default:
		}
	}))
	rec := &recorder{}
	tr := startClient(t, addr, ClientSettings{}, []string{"plant/#"}, rec.handle)
	waitSubscribed(t, s, "plant/probe", rec)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, tr.Publish(ctx, "STATE/host", []byte("ONLINE"), true))
	select {
	case v := <-got:
		assert.Equal(t, "ONLINE", v)
	case <-ctx.Done():
		t.Fatal("publish not received by broker")
	}
}

func TestClientStartValidation(t *testing.T) {
	for name, s := range map[string]ClientSettings{
		"bad url":       {ServerURL: "://nope", ClientID: "x"},
		"no client id":  {ServerURL: "mqtt://127.0.0.1:1883"},
		"no filters ok": {},
	} {
		t.Run(name, func(t *testing.T) {
			if name == "no filters ok" {
				tr := NewClient(ClientSettings{ServerURL: "mqtt://127.0.0.1:1", ClientID: "x", Logger: zap.NewNop()})
				assert.Error(t, tr.Start(context.Background(), nil, (&recorder{}).handle))
				return
			}
			s.Logger = zap.NewNop()
			assert.Error(t, NewClient(s).Start(context.Background(), []string{"#"}, (&recorder{}).handle))
		})
	}
}

func TestClientPublishBeforeStartFails(t *testing.T) {
	tr := NewClient(ClientSettings{ServerURL: "mqtt://127.0.0.1:1", ClientID: "x", Logger: zap.NewNop()})
	assert.Error(t, tr.Publish(context.Background(), "a", nil, false))
}

func TestMessageFromPublishWithoutProperties(t *testing.T) {
	m := messageFromPublish(&paho.Publish{Topic: "a", QoS: 1, Retain: true, Payload: []byte("x")})
	assert.Equal(t, byte(1), m.QoS)
	assert.True(t, m.Retain)
}
