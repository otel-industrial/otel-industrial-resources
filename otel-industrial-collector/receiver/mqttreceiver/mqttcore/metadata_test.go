// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package mqttcore

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore/transport"
)

func TestMessageMetadata(t *testing.T) {
	md := messageMetadata(transport.Message{
		Topic: "plant/line1/temp", ContentType: "application/json",
		UserProperties: map[string][]string{"unit": {"C"}},
		ClientID:       "edge-1", QoS: 1, Retain: true,
	})
	assert.Equal(t, []string{"plant/line1/temp"}, md.Get(MetadataTopic))
	assert.Equal(t, []string{"application/json"}, md.Get(MetadataContentType))
	assert.Equal(t, []string{"C"}, md.Get(MetadataUserPropertyPrefix+"unit"))
	assert.Equal(t, []string{"edge-1"}, md.Get(MetadataClientID))
	assert.Equal(t, []string{"1"}, md.Get(MetadataQoS))
	assert.Equal(t, []string{"true"}, md.Get(MetadataRetain))
}

func TestMessageMetadataOmitsEmptyFields(t *testing.T) {
	md := messageMetadata(transport.Message{Topic: "a/b"})
	assert.Empty(t, md.Get(MetadataContentType))
	assert.Empty(t, md.Get(MetadataClientID))
	assert.Equal(t, []string{"0"}, md.Get(MetadataQoS))
	assert.Equal(t, []string{"false"}, md.Get(MetadataRetain))
}
