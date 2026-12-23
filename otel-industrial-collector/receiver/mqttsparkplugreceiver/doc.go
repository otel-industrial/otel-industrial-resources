// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:generate go tool -modfile=../../internal/tools/go.mod go.opentelemetry.io/collector/cmd/mdatagen metadata.yaml

// Package mqttsparkplugreceiver implements an OpenTelemetry Collector
// receiver for the Eclipse Sparkplug specification. It runs an embedded MQTT
// broker that Sparkplug edge nodes publish to and reports their metrics.
package mqttsparkplugreceiver
