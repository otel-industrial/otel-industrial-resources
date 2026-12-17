// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package mqttreceiver

import (
	"context"
	"net"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/receiver/receivertest"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore/decoder"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore/transport"
)

// fakeFactory is a decoder factory that records each decoder it creates.
// tag tells two factories of the same type apart.
type fakeFactory struct {
	typ, tag string
	mu       *sync.Mutex
	created  *[]string
}

func newFake(typ, tag string) fakeFactory {
	return fakeFactory{typ: typ, tag: tag, mu: &sync.Mutex{}, created: &[]string{}}
}

func (f fakeFactory) Type() string            { return f.typ }
func (fakeFactory) CreateDefaultConfig() any  { return &struct{}{} }
func (fakeFactory) TopicFilters(any) []string { return []string{"fake/#"} }
func (f fakeFactory) Create(decoder.Settings, any) (decoder.Decoder, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	*f.created = append(*f.created, f.tag)
	return nopDecoder{}, nil
}

func (f fakeFactory) createdTags() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), *f.created...)
}

type nopDecoder struct{}

func (nopDecoder) Start(context.Context, decoder.Host) error       { return nil }
func (nopDecoder) Handle(context.Context, transport.Message) error { return nil }
func (nopDecoder) Shutdown(context.Context) error                  { return nil }

func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())
	return addr
}

// startWith creates and starts a metrics receiver that uses the decoder
// type, then shuts it down.
func startWith(t *testing.T, f receiver.Factory, typ string) error {
	t.Helper()
	cfg := f.CreateDefaultConfig().(*mqttcore.Config)
	cfg.Mode = mqttcore.ModeBroker
	cfg.Broker.AddrConfig.Endpoint = freePort(t)
	cfg.Decoder = &mqttcore.DecoderConfig{Type: typ}
	r, err := f.CreateMetrics(context.Background(), receivertest.NewNopSettings(f.Type()), cfg, consumertest.NewNop())
	if err != nil {
		return err
	}
	if err := r.Start(context.Background(), componenttest.NewNopHost()); err != nil {
		return err
	}
	return r.Shutdown(context.Background())
}

const unknownType = "unknown decoder type"

func TestNewFactoryOffersSparkplugB(t *testing.T) {
	require.NoError(t, startWith(t, NewFactory(), "sparkplug_b"))
	require.NoError(t, startWith(t, NewFactoryWithOptions(), "sparkplug_b"))
}

func TestWithDecodersDropsTheDefaults(t *testing.T) {
	a, b := newFake("a", "a"), newFake("b", "b")
	f := NewFactoryWithOptions(WithDecoders(a), WithDecoders(b))
	assert.ErrorContains(t, startWith(t, f, "sparkplug_b"), unknownType)
	require.NoError(t, startWith(t, f, "a"), "later WithDecoders calls merge")
	require.NoError(t, startWith(t, f, "b"))
}

func TestWithAdditionalDecodersKeepsTheDefaults(t *testing.T) {
	extra := newFake("extra", "e")
	f := NewFactoryWithOptions(WithAdditionalDecoders(extra))
	require.NoError(t, startWith(t, f, "sparkplug_b"))
	require.NoError(t, startWith(t, f, "extra"))
	assert.Equal(t, []string{"e"}, extra.createdTags())
}

func TestOptionOrderDoesNotMatter(t *testing.T) {
	for name, opts := range map[string]func(a, extra fakeFactory) []FactoryOption{
		"additional first": func(a, extra fakeFactory) []FactoryOption {
			return []FactoryOption{WithAdditionalDecoders(extra), WithDecoders(a)}
		},
		"additional last": func(a, extra fakeFactory) []FactoryOption {
			return []FactoryOption{WithDecoders(a), WithAdditionalDecoders(extra)}
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, extra := newFake("a", "a"), newFake("extra", "e")
			f := NewFactoryWithOptions(opts(a, extra)...)
			assert.ErrorContains(t, startWith(t, f, "sparkplug_b"), unknownType)
			require.NoError(t, startWith(t, f, "a"))
			require.NoError(t, startWith(t, f, "extra"))
		})
	}
}

func TestLastRegistrationWins(t *testing.T) {
	first, second := newFake("x", "first"), newFake("x", "second")
	f := NewFactoryWithOptions(WithAdditionalDecoders(first), WithDecoders(second))
	require.NoError(t, startWith(t, f, "x"))
	assert.Empty(t, first.createdTags())
	assert.Equal(t, []string{"second"}, second.createdTags())

	// A registration replaces a default decoder of the same type.
	override := newFake("sparkplug_b", "override")
	require.NoError(t, startWith(t, NewFactoryWithOptions(WithAdditionalDecoders(override)), "sparkplug_b"))
	assert.Equal(t, []string{"override"}, override.createdTags())
}

func TestMqttcoreHasNoDefaults(t *testing.T) {
	assert.ErrorContains(t, startWith(t, mqttcore.NewFactoryWithOptions(), "sparkplug_b"), unknownType)
}
