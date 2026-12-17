package transport

import (
	"context"
	"errors"
	"net"
	"sync"

	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/mochi-mqtt/server/v2/packets"
	"go.uber.org/zap"
)

// BrokerSettings configures the embedded broker transport.
type BrokerSettings struct {
	// Endpoint is the TCP address the broker listens on.
	Endpoint string
	Events   Events
	Logger   *zap.Logger
}

type brokerTransport struct {
	settings BrokerSettings

	mu      sync.Mutex
	server  *mqtt.Server
	filters []string
	handler Handler
	ctx     context.Context
	cancel  context.CancelFunc
}

// NewBroker returns a transport that runs an embedded MQTT broker and handles
// every message published to it that matches the filters.
func NewBroker(settings BrokerSettings) Transport {
	return &brokerTransport{settings: settings}
}

func (b *brokerTransport) Start(_ context.Context, filters []string, h Handler) error {
	if _, _, err := net.SplitHostPort(b.settings.Endpoint); err != nil {
		return err
	}
	server := mqtt.New(&mqtt.Options{InlineClient: true})
	if err := server.AddHook(new(auth.AllowHook), nil); err != nil {
		return err
	}
	if err := server.AddHook(&brokerHook{transport: b}, nil); err != nil {
		return err
	}
	if err := server.AddListener(listeners.NewTCP(listeners.Config{ID: "mqtt-tcp", Address: b.settings.Endpoint})); err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	b.mu.Lock()
	b.server, b.filters, b.handler, b.ctx, b.cancel = server, filters, h, ctx, cancel
	b.mu.Unlock()

	if err := server.Serve(); err != nil {
		cancel()
		return err
	}
	return nil
}

func (b *brokerTransport) Publish(_ context.Context, topic string, payload []byte, retain bool) error {
	b.mu.Lock()
	server := b.server
	b.mu.Unlock()
	if server == nil {
		return errors.New("broker transport not started")
	}
	return server.Publish(topic, payload, retain, 1)
}

func (b *brokerTransport) Shutdown(context.Context) error {
	b.mu.Lock()
	server, cancel := b.server, b.cancel
	b.server = nil
	b.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if server == nil {
		return nil
	}
	return server.Close()
}

func (b *brokerTransport) onPublish(cl *mqtt.Client, pk packets.Packet) error {
	if cl.Net.Inline {
		return nil
	}
	b.mu.Lock()
	filters, h, ctx := b.filters, b.handler, b.ctx
	b.mu.Unlock()
	if !matchAny(filters, pk.TopicName) {
		return nil
	}
	err := h(ctx, Message{
		Topic:          pk.TopicName,
		Payload:        pk.Payload,
		ContentType:    pk.Properties.ContentType,
		UserProperties: userProperties(pk.Properties.User),
		ClientID:       cl.ID,
		QoS:            pk.FixedHeader.Qos,
		Retain:         pk.FixedHeader.Retain,
	})
	if err != nil {
		b.settings.Logger.Warn("message not accepted",
			zap.String("client_id", cl.ID),
			zap.String("topic", pk.TopicName),
			zap.Error(err))
		// A reason code lets an MQTT v5 publisher see that QoS 1 delivery failed.
		return packets.ErrImplementationSpecificError
	}
	return nil
}

func matchAny(filters []string, topic string) bool {
	for _, f := range filters {
		if MatchFilter(f, topic) {
			return true
		}
	}
	return false
}

func userProperties(props []packets.UserProperty) map[string][]string {
	if len(props) == 0 {
		return nil
	}
	m := make(map[string][]string, len(props))
	for _, p := range props {
		m[p.Key] = append(m[p.Key], p.Val)
	}
	return m
}

type brokerHook struct {
	mqtt.HookBase
	transport *brokerTransport
}

func (h *brokerHook) ID() string { return "otelcol-mqtt" }

func (h *brokerHook) Provides(b byte) bool {
	return b == mqtt.OnConnect || b == mqtt.OnDisconnect || b == mqtt.OnPublish
}

func (h *brokerHook) OnConnect(cl *mqtt.Client, _ packets.Packet) error {
	h.transport.settings.Logger.Info("client connected",
		zap.String("client_id", cl.ID), zap.String("remote_addr", cl.Net.Remote))
	if f := h.transport.settings.Events.ClientConnected; f != nil {
		f(cl.ID)
	}
	return nil
}

func (h *brokerHook) OnDisconnect(cl *mqtt.Client, err error, _ bool) {
	h.transport.settings.Logger.Info("client disconnected",
		zap.String("client_id", cl.ID), zap.String("remote_addr", cl.Net.Remote), zap.Error(err))
	if f := h.transport.settings.Events.ClientDisconnected; f != nil {
		f(cl.ID)
	}
}

func (h *brokerHook) OnPublish(cl *mqtt.Client, pk packets.Packet) (packets.Packet, error) {
	return pk, h.transport.onPublish(cl, pk)
}
