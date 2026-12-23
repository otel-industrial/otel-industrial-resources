// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:generate go tool -modfile=../../internal/tools/go.mod go.opentelemetry.io/collector/cmd/mdatagen metadata.yaml

// Package bacnetreceiver implements an OpenTelemetry Collector receiver
// that polls BACnet/IP devices and converts object values and status flags
// into OpenTelemetry metrics.
package bacnetreceiver
