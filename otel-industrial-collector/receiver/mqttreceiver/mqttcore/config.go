// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package mqttcore

import (
	"errors"
	"fmt"
	"time"

	"go.opentelemetry.io/collector/component"
	"golang.org/x/text/encoding"

	"go.opentelemetry.io/collector/config/confignet"
	"go.opentelemetry.io/collector/config/configopaque"
	"go.opentelemetry.io/collector/config/configtls"
)

// Transport modes.
const (
	ModeBroker = "broker"
	ModeClient = "client"
)

// Config defines configuration for OTel MQTT Sparkplug receiver.
type Config struct {
	// Mode is client (subscribe to an external broker) or broker (run an
	// embedded MQTT broker). An empty mode means client.
	Mode   string       `mapstructure:"mode"`
	Broker BrokerConfig `mapstructure:"broker"`
	Client ClientConfig `mapstructure:"client"`
	// Topics are the MQTT topic filters to handle. A decoder supplies its own
	// default filters; an encoding needs them set.
	Topics []string `mapstructure:"topics"`
	// Decoder selects a stateful protocol decoder.
	Decoder *DecoderConfig `mapstructure:"decoder"`
	// Encoding is either a charset for raw passthrough (utf-8 by default,
	// nop, or any IANA name, as in tcplog) or the ID of an encoding extension.
	Encoding string `mapstructure:"encoding"`
}

// BrokerConfig configures the embedded broker.
type BrokerConfig struct {
	AddrConfig confignet.AddrConfig `mapstructure:",squash"`
}

// ClientConfig configures the subscriber connection to an external broker.
type ClientConfig struct {
	// Endpoint is the broker URL, such as mqtt://host:1883 or tls://host:8883.
	Endpoint string                 `mapstructure:"endpoint"`
	ClientID string                 `mapstructure:"client_id"`
	Username string                 `mapstructure:"username"`
	Password configopaque.String    `mapstructure:"password"`
	TLS      configtls.ClientConfig `mapstructure:"tls"`
	// SessionExpiry keeps the broker-side session for this long after a
	// disconnect, so QoS 1 messages queue while the collector is down.
	SessionExpiry time.Duration `mapstructure:"session_expiry"`
	KeepAlive     time.Duration `mapstructure:"keep_alive"`
	// SharedGroup subscribes through $share/<group>/ so several collectors
	// split the messages. Not allowed with a stateful decoder.
	SharedGroup string `mapstructure:"shared_group"`
}

// DecoderConfig selects a registered decoder and holds its settings.
type DecoderConfig struct {
	Type   string         `mapstructure:"type"`
	Config map[string]any `mapstructure:"config"`
}

// Validate checks the configuration.
func (c *Config) Validate() error {
	switch c.Mode {
	case ModeBroker:
	case "", ModeClient:
		if c.Client.Endpoint == "" {
			return errors.New("client.endpoint is required in client mode, the default; set mode: broker to run the embedded broker")
		}
		if c.Client.ClientID == "" {
			return errors.New("client.client_id is required in client mode, the default; set mode: broker to run the embedded broker")
		}
	default:
		return fmt.Errorf("mode must be %q or %q, got %q", ModeBroker, ModeClient, c.Mode)
	}
	if c.Decoder != nil && c.Encoding != "" {
		return errors.New("set decoder or encoding, not both")
	}
	if c.Decoder == nil {
		if _, _, err := c.payloadMode(); err != nil {
			return err
		}
		if len(c.Topics) == 0 {
			return errors.New("topics are required without a decoder")
		}
		return nil
	}
	// The decoder type and its settings are checked when the receiver is
	// created, since the factory decides which decoders exist.
	//
	// Every decoder keeps state across messages, and a shared subscription
	// would split a device's BIRTH and DATA across collectors.
	if c.Client.SharedGroup != "" {
		return errors.New("client.shared_group cannot be used with a stateful decoder")
	}
	return nil
}

// payloadMode tells raw passthrough from an encoding extension when no
// decoder is set. A known charset name, or none, means raw passthrough with
// that charset; any other name is an encoding extension ID.
func (c *Config) payloadMode() (encoding.Encoding, *component.ID, error) {
	if cs, err := lookupCharset(c.Encoding); err == nil {
		return cs, nil, nil
	}
	var id component.ID
	if err := id.UnmarshalText([]byte(c.Encoding)); err != nil {
		return nil, nil, fmt.Errorf("encoding %q is neither a known charset nor an extension ID: %w", c.Encoding, err)
	}
	return nil, &id, nil
}
