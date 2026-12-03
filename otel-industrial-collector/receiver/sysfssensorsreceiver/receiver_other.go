//go:build !linux

package sysfssensorsreceiver

import (
	"context"
	"errors"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/receiver"
)

var errLinuxOnly = errors.New("sysfs sensors receiver requires Linux")

// unsupportedReceiver lets a collector with this receiver build everywhere,
// and fails at Start on platforms without sysfs.
type unsupportedReceiver struct{}

func newMetricsReceiver(*Config, receiver.Settings, consumer.Metrics) (receiver.Metrics, error) {
	return unsupportedReceiver{}, nil
}

func (unsupportedReceiver) Start(context.Context, component.Host) error { return errLinuxOnly }

func (unsupportedReceiver) Shutdown(context.Context) error { return nil }
