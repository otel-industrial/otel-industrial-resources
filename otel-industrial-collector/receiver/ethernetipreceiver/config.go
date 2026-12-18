package ethernetipreceiver

import (
	"errors"
	"fmt"
	"time"

	"go.opentelemetry.io/collector/config/configretry"
	"go.opentelemetry.io/collector/scraper/scraperhelper"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/ethernetipreceiver/internal/metadata"
)

// Config defines configuration for the EtherNet/IP receiver.
type Config struct {
	scraperhelper.ControllerConfig `mapstructure:",squash"`
	metadata.MetricsBuilderConfig  `mapstructure:",squash"`

	// Host is the address of the EtherNet/IP device, e.g. "192.168.1.10"
	// or a hostname. Do not include a port here; use Port instead.
	Host string `mapstructure:"host"`

	// Port is the CIP port on the device. Defaults to 44818, the
	// standard EtherNet/IP port.
	Port uint `mapstructure:"port"`

	// DeviceName is an optional user-friendly name for the device,
	// populated into the ethernetip.device.name resource attribute.
	// If empty, that attribute is omitted from emitted metrics.
	DeviceName string `mapstructure:"device_name"`

	// Tags is the fixed list of PLC tag names to poll.
	Tags []string `mapstructure:"tags"`

	// RequestTimeout is the timeout for connecting and for each CIP request.
	// The embedded ControllerConfig owns `timeout`, the deadline for a whole
	// scrape.
	RequestTimeout time.Duration `mapstructure:"request_timeout"`

	// ReconnectOnFailure is the backoff between reconnects to a device that
	// is down.
	ReconnectOnFailure configretry.BackOffConfig `mapstructure:"reconnect_on_failure"`

	// Identity reads the device's CIP Identity Object and reports it as
	// resource attributes. Off by default.
	Identity IdentityConfig `mapstructure:"identity"`
}

// IdentityConfig controls reading the device identity.
type IdentityConfig struct {
	Enabled bool `mapstructure:"enabled"`
	// Interval is how often the identity is read again. Identity rarely
	// changes, so this is much longer than collection_interval.
	Interval time.Duration `mapstructure:"interval"`
}

func (cfg *Config) Validate() error {
	if cfg.Host == "" {
		return errors.New("host must be specified")
	}
	if cfg.Port > 65535 {
		return fmt.Errorf("port %d is not a valid TCP port (must be 0-65535; 0 uses the client default)", cfg.Port)
	}
	if cfg.RequestTimeout <= 0 {
		return errors.New("request_timeout must be a positive duration")
	}
	if len(cfg.Tags) == 0 {
		return errors.New("at least one tag must be specified")
	}
	if cfg.Identity.Enabled && cfg.Identity.Interval <= 0 {
		return errors.New("identity.interval must be a positive duration")
	}
	return nil
}
