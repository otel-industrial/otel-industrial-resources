// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package mqttcore

import (
	"strconv"

	"go.opentelemetry.io/collector/client"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore/transport"
)

// Message metadata keys. The receiver passes them to encoding extensions with
// encoding.WithMessageMetadata, puts them in the request context, and sets
// them as attributes on raw passthrough records.
const (
	MetadataTopic              = "mqtt.topic"
	MetadataContentType        = "mqtt.content_type"
	MetadataUserPropertyPrefix = "mqtt.user_property."
)

// More message metadata keys.
const (
	MetadataClientID = "mqtt.client_id"
	MetadataQoS      = "mqtt.qos"
	MetadataRetain   = "mqtt.retain"
)

func messageMetadata(msg transport.Message) client.Metadata {
	m := make(map[string][]string, len(msg.UserProperties)+2)
	m[MetadataTopic] = []string{msg.Topic}
	if msg.ContentType != "" {
		m[MetadataContentType] = []string{msg.ContentType}
	}
	if msg.ClientID != "" {
		m[MetadataClientID] = []string{msg.ClientID}
	}
	m[MetadataQoS] = []string{strconv.Itoa(int(msg.QoS))}
	m[MetadataRetain] = []string{strconv.FormatBool(msg.Retain)}
	for k, v := range msg.UserProperties {
		m[MetadataUserPropertyPrefix+k] = v
	}
	return client.NewMetadata(m)
}
