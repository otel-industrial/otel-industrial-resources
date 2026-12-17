package transport

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/eclipse/paho.golang/paho"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func startBroker(t *testing.T, filters []string, h Handler, ev Events) (Transport, string) {
	t.Helper()
	addr := freeAddr(t)
	tr := NewBroker(BrokerSettings{Endpoint: addr, Events: ev, Logger: zap.NewNop()})
	require.NoError(t, tr.Start(context.Background(), filters, h))
	t.Cleanup(func() { require.NoError(t, tr.Shutdown(context.Background())) })
	return tr, addr
}

func TestBrokerDeliversMatchingMessages(t *testing.T) {
	rec := &recorder{}
	_, addr := startBroker(t, []string{"spBv1.0/#"}, rec.handle, Events{})
	c := dialClient(t, addr, "edge", nil)

	_, err := publish(t, c, "other/topic", "x")
	require.NoError(t, err)
	_, err = publish(t, c, "spBv1.0/g/NDATA/n", "y")
	require.NoError(t, err)

	require.Eventually(t, func() bool { return rec.count() == 1 }, 5*time.Second, 10*time.Millisecond)
	m := rec.all()[0]
	assert.Equal(t, "spBv1.0/g/NDATA/n", m.Topic)
	assert.Equal(t, []byte("y"), m.Payload)
	assert.Equal(t, "edge", m.ClientID)
	assert.Equal(t, byte(1), m.QoS)
	assert.False(t, m.Retain)
}

func TestBrokerReportsRetainFlag(t *testing.T) {
	rec := &recorder{}
	_, addr := startBroker(t, []string{"plant/#"}, rec.handle, Events{})
	c := dialClient(t, addr, "edge", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := c.Publish(ctx, &paho.Publish{Topic: "plant/state", QoS: 0, Retain: true, Payload: []byte("on")})
	require.NoError(t, err)

	require.Eventually(t, func() bool { return rec.count() == 1 }, 5*time.Second, 10*time.Millisecond)
	m := rec.all()[0]
	assert.True(t, m.Retain)
	assert.Equal(t, byte(0), m.QoS)
}

func TestBrokerHandlerErrorRejectsPublish(t *testing.T) {
	_, addr := startBroker(t, []string{"#"}, func(context.Context, Message) error {
		return errors.New("consumer refused")
	}, Events{})
	c := dialClient(t, addr, "edge", nil)

	resp, err := publish(t, c, "a/b", "x")
	if err == nil {
		require.NotNil(t, resp)
		assert.GreaterOrEqual(t, resp.ReasonCode, byte(0x80))
	}
}

func TestBrokerPublishReachesSubscribers(t *testing.T) {
	tr, addr := startBroker(t, []string{"spBv1.0/#"}, (&recorder{}).handle, Events{})
	got := make(chan *paho.Publish, 1)
	c := dialClient(t, addr, "app", func(p *paho.Publish) { got <- p })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := c.Subscribe(ctx, &paho.Subscribe{Subscriptions: []paho.SubscribeOptions{{Topic: "STATE/#", QoS: 1}}})
	require.NoError(t, err)

	require.NoError(t, tr.Publish(ctx, "STATE/host", []byte("ONLINE"), false))
	select {
	case p := <-got:
		assert.Equal(t, "STATE/host", p.Topic)
		assert.Equal(t, []byte("ONLINE"), p.Payload)
	case <-ctx.Done():
		t.Fatal("published message not received")
	}
}

func TestBrokerPublishBeforeStartFails(t *testing.T) {
	tr := NewBroker(BrokerSettings{Endpoint: freeAddr(t), Logger: zap.NewNop()})
	assert.Error(t, tr.Publish(context.Background(), "a", nil, false))
}

func TestBrokerReportsClientLifecycle(t *testing.T) {
	var mu sync.Mutex
	var events []string
	record := func(e string) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, e)
	}
	_, addr := startBroker(t, []string{"#"}, (&recorder{}).handle, Events{
		ClientConnected:    func(id string) { record("up:" + id) },
		ClientDisconnected: func(id string) { record("down:" + id) },
	})
	c := dialClient(t, addr, "edge", nil)
	require.NoError(t, c.Disconnect(&paho.Disconnect{}))

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(events) == 2
	}, 5*time.Second, 10*time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"up:edge", "down:edge"}, events)
}

func TestBrokerStartFailsOnBadEndpoint(t *testing.T) {
	tr := NewBroker(BrokerSettings{Endpoint: "256.0.0.1:bad", Logger: zap.NewNop()})
	assert.Error(t, tr.Start(context.Background(), []string{"#"}, (&recorder{}).handle))
}
