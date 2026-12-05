package bacnetreceiver

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/worldiety/bacnet/common/types"
	"go.opentelemetry.io/collector/config/configretry"
	"go.opentelemetry.io/collector/scraper/scraperhelper"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/bacnetreceiver/internal/metadata"
)

// defaultPort is the standard BACnet/IP UDP port (0xBAC0).
const defaultPort = "47808"

// maxInstance is the largest valid object instance; 4194303 means
// "unspecified" in BACnet and can't address a real object.
const maxInstance = 4194302

// objectTypeMultiStateValue is the standard object type 19. The library
// defines no constant for it.
const objectTypeMultiStateValue types.ObjectType = 19

// supportedTypes maps the config spelling (the standard object type name)
// to its BACnet object type.
var supportedTypes = map[string]types.ObjectType{
	"analog-input":      types.ObjectTypeAnalogInput,
	"analog-value":      types.ObjectTypeAnalogValue,
	"binary-input":      types.ObjectTypeBinaryInput,
	"binary-value":      types.ObjectTypeBinaryValue,
	"multi-state-input": types.ObjectTypeMultiStateInput,
	"multi-state-value": objectTypeMultiStateValue,
}

// Config defines configuration for the BACnet receiver.
type Config struct {
	scraperhelper.ControllerConfig `mapstructure:",squash"`
	metadata.MetricsBuilderConfig  `mapstructure:",squash"`

	// Endpoint is the device's BACnet/IP address, "host" or "host:port".
	// The port defaults to 47808.
	Endpoint string `mapstructure:"endpoint"`

	// DeviceInstance is the instance number of the device's Device object.
	DeviceInstance uint32 `mapstructure:"device_instance"`

	// DeviceName is an optional user-friendly name for the device,
	// populated into the bacnet.device.name resource attribute.
	DeviceName string `mapstructure:"device_name"`

	// Objects is the fixed list of objects to poll.
	Objects []ObjectConfig `mapstructure:"objects"`

	// RequestTimeout is the timeout for each BACnet request. Each request is
	// sent once, with no retries. The embedded ControllerConfig owns
	// `timeout`, the deadline for a whole scrape.
	RequestTimeout time.Duration `mapstructure:"request_timeout"`

	// RPMTimeoutsBeforeFallback is the number of consecutive polls in which
	// ReadPropertyMultiple times out while ReadProperty still answers before
	// the receiver switches the device to ReadProperty until it next stops
	// answering. 0 disables the switch, so a timeout then only falls back
	// for that poll.
	RPMTimeoutsBeforeFallback int `mapstructure:"rpm_timeouts_before_fallback"`

	// ReconnectOnFailure is the backoff before polling a device that stopped
	// answering again. Polls inside the wait are skipped and report the
	// device down. The UDP socket is kept open.
	ReconnectOnFailure configretry.BackOffConfig `mapstructure:"reconnect_on_failure"`
}

// ObjectConfig is one object to poll.
type ObjectConfig struct {
	// Type is the standard object type name, for example "analog-input".
	Type string `mapstructure:"type"`
	// Instance is the object instance number.
	Instance uint32 `mapstructure:"instance"`
	// Name is an optional human-readable name, reported as bacnet.object.name.
	Name string `mapstructure:"name"`
}

// address returns the endpoint with the default port filled in.
func (cfg *Config) address() string {
	if _, _, err := net.SplitHostPort(cfg.Endpoint); err == nil {
		return cfg.Endpoint
	}
	return net.JoinHostPort(cfg.Endpoint, defaultPort)
}

// Validate checks the configuration.
func (cfg *Config) Validate() error {
	if cfg.Endpoint == "" {
		return errors.New("endpoint must be specified")
	}
	host, port, err := net.SplitHostPort(cfg.address())
	if err != nil {
		return fmt.Errorf("endpoint %q: %w", cfg.Endpoint, err)
	}
	if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
		return fmt.Errorf("endpoint %q: BACnet/IP needs an IPv4 address or a host name", cfg.Endpoint)
	}
	if p, err := strconv.ParseUint(port, 10, 16); err != nil || p == 0 {
		return fmt.Errorf("endpoint %q: port must be 1-65535", cfg.Endpoint)
	}
	if cfg.DeviceInstance > maxInstance {
		return fmt.Errorf("device_instance %d exceeds %d", cfg.DeviceInstance, maxInstance)
	}
	if cfg.RequestTimeout <= 0 {
		return errors.New("request_timeout must be a positive duration")
	}
	if cfg.RPMTimeoutsBeforeFallback < 0 {
		return errors.New("rpm_timeouts_before_fallback must not be negative")
	}
	if len(cfg.Objects) == 0 {
		return errors.New("at least one object must be specified")
	}
	seen := make(map[ObjectConfig]bool, len(cfg.Objects))
	for i, o := range cfg.Objects {
		if _, ok := supportedTypes[o.Type]; !ok {
			return fmt.Errorf("objects[%d]: unsupported type %q", i, o.Type)
		}
		if o.Instance > maxInstance {
			return fmt.Errorf("objects[%d]: instance %d exceeds %d", i, o.Instance, maxInstance)
		}
		key := ObjectConfig{Type: o.Type, Instance: o.Instance}
		if seen[key] {
			return fmt.Errorf("objects[%d]: duplicate %s %d", i, o.Type, o.Instance)
		}
		seen[key] = true
	}
	return nil
}
