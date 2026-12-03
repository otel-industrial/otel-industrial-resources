// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:generate go tool -modfile=../../internal/tools/go.mod go.opentelemetry.io/collector/cmd/mdatagen metadata.yaml

// Package sysfssensorsreceiver implements an OpenTelemetry Collector receiver
// that reads Linux Industrial I/O (IIO) and hardware monitoring (hwmon)
// sensors through sysfs and reports them as metrics.
package sysfssensorsreceiver
