// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package mqttcore

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/receiver/receivertest"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore/decoder"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore/transport"
)

type fakeConfig struct {
	HostID  string   `mapstructure:"host_id"`
	Metrics []string `mapstructure:"metrics"`
	Level   int      `mapstructure:"level"`
}

func (c *fakeConfig) Validate() error {
	if c.Level < 0 {
		return errors.New("level must not be negative")
	}
	return nil
}

// fakeFactory is a decoder factory that records the config it creates a
// decoder with. tag tells two factories of the same type apart.
type fakeFactory struct {
	typ string
	tag string

	mu      *sync.Mutex
	created *[]string
	config  **fakeConfig
}

func newFake(typ, tag string) fakeFactory {
	var cfg *fakeConfig
	return fakeFactory{typ: typ, tag: tag, mu: &sync.Mutex{}, created: &[]string{}, config: &cfg}
}

func (f fakeFactory) Type() string            { return f.typ }
func (fakeFactory) CreateDefaultConfig() any  { return &fakeConfig{} }
func (fakeFactory) TopicFilters(any) []string { return []string{"fake/#"} }
func (f fakeFactory) createdTags() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), *f.created...)
}
func (f fakeFactory) lastConfig() *fakeConfig { f.mu.Lock(); defer f.mu.Unlock(); return *f.config }
func (f fakeFactory) Create(_ decoder.Settings, cfg any) (decoder.Decoder, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	*f.created = append(*f.created, f.tag)
	*f.config = cfg.(*fakeConfig)
	return nopDecoder{}, nil
}

type nopDecoder struct{}

func (nopDecoder) Start(context.Context, decoder.Host) error       { return nil }
func (nopDecoder) Handle(context.Context, transport.Message) error { return nil }
func (nopDecoder) Shutdown(context.Context) error                  { return nil }

func decoderConfig(t *testing.T, typ string) *Config {
	t.Helper()
	cfg := createDefaultConfig().(*Config)
	cfg.Mode = ModeBroker
	cfg.Broker.AddrConfig.Endpoint = freePort(t)
	if typ != "" {
		cfg.Decoder = &DecoderConfig{Type: typ}
	}
	return cfg
}

// startWith creates and starts a metrics receiver, then shuts it down.
func startWith(t *testing.T, f receiver.Factory, cfg *Config) error {
	t.Helper()
	r, err := f.CreateMetrics(context.Background(), receivertest.NewNopSettings(f.Type()), cfg, consumertest.NewNop())
	if err != nil {
		return err
	}
	if err := r.Start(context.Background(), componenttest.NewNopHost()); err != nil {
		return err
	}
	return r.Shutdown(context.Background())
}

func TestFactoryType(t *testing.T) {
	assert.Equal(t, component.MustNewType("mqtt"), NewFactoryWithOptions().Type())
}

func TestNewFactoryWithOptionsHasNoSparkplugB(t *testing.T) {
	err := startWith(t, NewFactoryWithOptions(), decoderConfig(t, "sparkplug_b"))
	assert.ErrorContains(t, err, `unknown decoder type "sparkplug_b"`)
}

func TestOptionsRegisterWithoutDefaults(t *testing.T) {
	a, b := newFake("a", "a"), newFake("b", "b")
	f := NewFactoryWithOptions(WithDecoders(a), WithAdditionalDecoders(b))
	require.NoError(t, startWith(t, f, decoderConfig(t, "a")))
	require.NoError(t, startWith(t, f, decoderConfig(t, "b")))
	assert.ErrorContains(t, startWith(t, f, decoderConfig(t, "sparkplug_b")), "unknown decoder type")
}

func TestLastRegistrationWins(t *testing.T) {
	first, second := newFake("x", "first"), newFake("x", "second")
	f := NewFactoryWithOptions(WithAdditionalDecoders(first), WithDecoders(second))
	require.NoError(t, startWith(t, f, decoderConfig(t, "x")))
	assert.Empty(t, first.createdTags())
	assert.Equal(t, []string{"second"}, second.createdTags())
}

func TestDecoderConfigErrorsAtCreate(t *testing.T) {
	fake := newFake("fake", "f")
	f := NewFactoryWithOptions(WithAdditionalDecoders(fake))
	set := receivertest.NewNopSettings(f.Type())
	for name, tc := range map[string]struct {
		decoder *DecoderConfig
		wantErr string
	}{
		"unknown type":   {&DecoderConfig{Type: "nope"}, `unknown decoder type "nope"`},
		"invalid config": {&DecoderConfig{Type: "fake", Config: map[string]any{"level": -1}}, "level must not be negative"},
		"unknown key":    {&DecoderConfig{Type: "fake", Config: map[string]any{"nope": 1}}, "nope"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := decoderConfig(t, "")
			cfg.Decoder = tc.decoder
			_, err := f.CreateMetrics(context.Background(), set, cfg, consumertest.NewNop())
			assert.ErrorContains(t, err, tc.wantErr)
			_, err = f.CreateLogs(context.Background(), set, cfg, consumertest.NewNop())
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestRawPassthroughIsLogsOnly(t *testing.T) {
	cfg := decoderConfig(t, "")
	cfg.Topics = []string{"plant/#"}
	f := NewFactoryWithOptions()
	_, err := f.CreateMetrics(context.Background(), receivertest.NewNopSettings(f.Type()), cfg, consumertest.NewNop())
	assert.ErrorContains(t, err, "raw passthrough produces logs only")
	_, err = f.CreateLogs(context.Background(), receivertest.NewNopSettings(f.Type()), cfg, consumertest.NewNop())
	assert.NoError(t, err)
}

func TestNewFactoryHasNoDecoders(t *testing.T) {
	f := NewFactory()
	assert.Equal(t, component.MustNewType("mqtt"), f.Type())

	cfg := decoderConfig(t, "")
	cfg.Topics = []string{"plant/#"}
	require.NoError(t, cfg.Validate())
	r, err := f.CreateLogs(context.Background(), receivertest.NewNopSettings(f.Type()), cfg, consumertest.NewNop())
	require.NoError(t, err, "raw passthrough needs no decoder")
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	require.NoError(t, r.Shutdown(context.Background()))

	assert.ErrorContains(t, startWith(t, f, decoderConfig(t, "sparkplug_b")), `unknown decoder type "sparkplug_b"`)
}
