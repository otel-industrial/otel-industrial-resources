// Package transport moves MQTT messages between the receiver and either an
// embedded broker or an external broker.
package transport

import (
	"context"
	"strings"
)

// Message is one MQTT application message.
type Message struct {
	Topic          string
	Payload        []byte
	ContentType    string
	UserProperties map[string][]string
	// ClientID is the publishing client's ID, when the transport knows it.
	ClientID string
	// QoS is the delivery QoS of the message.
	QoS byte
	// Retain reports a retained message.
	Retain bool
}

// Handler processes one message. A nil error acknowledges the message.
type Handler func(ctx context.Context, msg Message) error

// Events receives client lifecycle notifications. Only the broker transport
// can see other clients connect and disconnect.
type Events struct {
	ClientConnected    func(clientID string)
	ClientDisconnected func(clientID string)
}

// Transport delivers messages that match a set of topic filters to a handler
// and publishes messages on behalf of the receiver.
type Transport interface {
	Start(ctx context.Context, filters []string, h Handler) error
	Publish(ctx context.Context, topic string, payload []byte, retain bool) error
	Shutdown(ctx context.Context) error
}

// MatchFilter reports whether topic matches the MQTT topic filter, including
// the + and # wildcards.
func MatchFilter(filter, topic string) bool {
	if rest, ok := strings.CutPrefix(filter, "$share/"); ok {
		_, filter, _ = strings.Cut(rest, "/")
	}
	if strings.HasPrefix(topic, "$") && !strings.HasPrefix(filter, "$") {
		return false
	}
	f := strings.Split(filter, "/")
	t := strings.Split(topic, "/")
	for i, level := range f {
		if level == "#" {
			return true
		}
		if i >= len(t) {
			return false
		}
		if level != "+" && level != t[i] {
			return false
		}
	}
	return len(f) == len(t)
}
