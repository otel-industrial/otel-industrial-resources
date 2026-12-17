package transport

import (
	"context"
	"crypto/tls"
	"errors"
	"net/url"
	"sync"
	"time"

	"github.com/eclipse/paho.golang/autopaho"
	"github.com/eclipse/paho.golang/paho"
	"go.uber.org/zap"
)

// ClientSettings configures the subscriber transport.
type ClientSettings struct {
	// ServerURL is the broker URL, such as mqtt://host:1883 or tls://host:8883.
	ServerURL string
	ClientID  string
	Username  string
	Password  string
	TLS       *tls.Config
	// SessionExpiry keeps the broker-side session, and messages queued for it,
	// for this long after a disconnect.
	SessionExpiry time.Duration
	KeepAlive     time.Duration
	// SharedGroup, when set, subscribes through $share/<group>/ so several
	// receivers split the messages.
	SharedGroup string
	Logger      *zap.Logger
}

type clientTransport struct {
	settings ClientSettings

	mu     sync.Mutex
	cm     *autopaho.ConnectionManager
	cancel context.CancelFunc
}

// NewClient returns a transport that subscribes to an external broker with
// QoS 1 and acknowledges each message only after the handler accepts it.
func NewClient(settings ClientSettings) Transport {
	return &clientTransport{settings: settings}
}

func (c *clientTransport) Start(_ context.Context, filters []string, h Handler) error {
	if c.settings.ClientID == "" {
		return errors.New("client_id is required")
	}
	if len(filters) == 0 {
		return errors.New("at least one topic filter is required")
	}
	u, err := url.Parse(c.settings.ServerURL)
	if err != nil {
		return err
	}

	subs := make([]paho.SubscribeOptions, len(filters))
	for i, f := range filters {
		if c.settings.SharedGroup != "" {
			f = "$share/" + c.settings.SharedGroup + "/" + f
		}
		subs[i] = paho.SubscribeOptions{Topic: f, QoS: 1}
	}

	ctx, cancel := context.WithCancel(context.Background())
	logger := c.settings.Logger
	cfg := autopaho.ClientConfig{
		ServerUrls:                    []*url.URL{u},
		TlsCfg:                        c.settings.TLS,
		KeepAlive:                     uint16(c.settings.KeepAlive / time.Second),
		CleanStartOnInitialConnection: false,
		SessionExpiryInterval:         uint32(c.settings.SessionExpiry / time.Second),
		ConnectUsername:               c.settings.Username,
		ConnectPassword:               []byte(c.settings.Password),
		ReconnectBackoff:              func(int) time.Duration { return time.Second },
		OnConnectionUp: func(cm *autopaho.ConnectionManager, _ *paho.Connack) {
			// Subscribe in a goroutine: this callback must not block.
			go func() {
				if _, err := cm.Subscribe(ctx, &paho.Subscribe{Subscriptions: subs}); err != nil {
					logger.Error("subscribe failed", zap.Error(err))
				}
			}()
		},
		OnConnectError: func(err error) { logger.Warn("connection attempt failed", zap.Error(err)) },
		ClientConfig: paho.ClientConfig{
			ClientID:                   c.settings.ClientID,
			EnableManualAcknowledgment: true,
			OnPublishReceived: []func(paho.PublishReceived) (bool, error){
				func(pr paho.PublishReceived) (bool, error) {
					err := h(ctx, messageFromPublish(pr.Packet))
					if err != nil {
						// Leave the message unacknowledged; the broker resends
						// it when the session reconnects.
						logger.Warn("message not accepted", zap.String("topic", pr.Packet.Topic), zap.Error(err))
						return true, nil
					}
					if err := pr.Client.Ack(pr.Packet); err != nil {
						logger.Warn("ack failed", zap.String("topic", pr.Packet.Topic), zap.Error(err))
					}
					return true, nil
				},
			},
		},
	}
	if c.settings.KeepAlive == 0 {
		cfg.KeepAlive = 30
	}

	cm, err := autopaho.NewConnection(ctx, cfg)
	if err != nil {
		cancel()
		return err
	}
	c.mu.Lock()
	c.cm, c.cancel = cm, cancel
	c.mu.Unlock()
	return nil
}

func messageFromPublish(p *paho.Publish) Message {
	m := Message{Topic: p.Topic, Payload: p.Payload, QoS: p.QoS, Retain: p.Retain}
	if p.Properties == nil {
		return m
	}
	m.ContentType = p.Properties.ContentType
	if len(p.Properties.User) > 0 {
		m.UserProperties = make(map[string][]string, len(p.Properties.User))
		for _, u := range p.Properties.User {
			m.UserProperties[u.Key] = append(m.UserProperties[u.Key], u.Value)
		}
	}
	return m
}

func (c *clientTransport) Publish(ctx context.Context, topic string, payload []byte, retain bool) error {
	c.mu.Lock()
	cm := c.cm
	c.mu.Unlock()
	if cm == nil {
		return errors.New("client transport not started")
	}
	if err := cm.AwaitConnection(ctx); err != nil {
		return err
	}
	_, err := cm.Publish(ctx, &paho.Publish{Topic: topic, QoS: 1, Retain: retain, Payload: payload})
	return err
}

func (c *clientTransport) Shutdown(ctx context.Context) error {
	c.mu.Lock()
	cm, cancel := c.cm, c.cancel
	c.cm = nil
	c.mu.Unlock()
	if cm == nil {
		return nil
	}
	defer cancel()
	err := cm.Disconnect(ctx)
	if errors.Is(err, autopaho.ConnectionDownError) {
		return nil
	}
	return err
}

func (c *clientTransport) dropConnectionForTest() {
	c.mu.Lock()
	cm := c.cm
	c.mu.Unlock()
	cm.TerminateConnectionForTest()
}
