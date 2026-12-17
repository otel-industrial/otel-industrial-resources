// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package mqttreceiver is the MQTT receiver with its default decoders. Use
// mqttcore for a receiver that links no decoders.
package mqttreceiver // import "github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver"

import (
	"go.opentelemetry.io/collector/receiver"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/mqttdecoder/sparkplugb"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore/decoder"
)

// FactoryOption changes the decoders a factory offers.
type FactoryOption func(*options)

type options struct {
	// registered holds the decoders from both options, in option order, so
	// that the last registration of a type wins.
	registered         []decoder.Factory
	defaultsOverridden bool
}

// WithDecoders registers decoder factories and removes the default decoders,
// so only registered decoders are offered. Later calls merge with earlier
// ones, and decoders from WithAdditionalDecoders are kept, whatever the order
// of the options.
//
// Example, with only a custom decoder:
//
//	mqttreceiver.NewFactoryWithOptions(
//	    mqttreceiver.WithDecoders(mydecoder.NewFactory()),
//	)
func WithDecoders(factories ...decoder.Factory) FactoryOption {
	return func(o *options) {
		o.defaultsOverridden = true
		o.registered = append(o.registered, factories...)
	}
}

// WithAdditionalDecoders registers decoder factories next to the default
// decoders. A factory whose type matches a default decoder replaces it. When
// the same type is registered more than once, by either option, the last
// registration wins.
func WithAdditionalDecoders(factories ...decoder.Factory) FactoryOption {
	return func(o *options) {
		o.registered = append(o.registered, factories...)
	}
}

// defaultDecoders returns the decoders NewFactory offers.
func defaultDecoders() []decoder.Factory {
	return []decoder.Factory{
		sparkplugb.NewFactory(),
	}
}

// NewFactory creates a factory for the MQTT receiver with the default
// decoders. This package imports every default decoder, including the ones
// licensed in part under EPL-2.0; build from mqttcore to link none of them.
func NewFactory() receiver.Factory {
	return NewFactoryWithOptions()
}

// NewFactoryWithOptions creates a factory for the MQTT receiver with the
// default decoders, changed by the options.
func NewFactoryWithOptions(opts ...FactoryOption) receiver.Factory {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	var all []decoder.Factory
	if !o.defaultsOverridden {
		all = defaultDecoders()
	}
	all = append(all, o.registered...)
	return mqttcore.NewFactoryWithOptions(mqttcore.WithDecoders(all...))
}
