package bacnetreceiver

import (
	"context"
	"fmt"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver"
	"go.uber.org/zap"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/industrialscraper"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/bacnetreceiver/internal/metadata"
)

// bacnetConn adapts a bacnetClient to industrialscraper.Conn. BACnet/IP has
// no cheap liveness round-trip separate from a read, so there's no Pinger.
type bacnetConn struct{ c bacnetClient }

func (c bacnetConn) Connect(ctx context.Context) error { return c.c.Connect(ctx) }
func (c bacnetConn) Close(ctx context.Context) error   { return c.c.Close(ctx) }

type bacnetScraper struct {
	cfg      *Config
	settings receiver.Settings
	mb       *metadata.MetricsBuilder
	client   bacnetClient
	sess     *industrialscraper.Session
	lim      *industrialscraper.Limiter
}

func newScraper(cfg *Config, settings receiver.Settings) *bacnetScraper {
	setLibraryLogger(settings.Logger)
	return newScraperWithClient(cfg, settings, newWorldietyClient(cfg))
}

func newScraperWithClient(cfg *Config, settings receiver.Settings, client bacnetClient, opts ...industrialscraper.SessionOption) *bacnetScraper {
	return &bacnetScraper{
		cfg:      cfg,
		settings: settings,
		mb:       metadata.NewMetricsBuilder(cfg.MetricsBuilderConfig, settings),
		client:   client,
		sess:     industrialscraper.NewSession(bacnetConn{client}, cfg.ReconnectOnFailure, opts...),
		lim:      industrialscraper.DeviceLimiter(cfg.address()),
	}
}

func (s *bacnetScraper) shutdown(ctx context.Context) error {
	if err := s.sess.Close(ctx); err != nil {
		s.settings.Logger.Warn("error closing BACnet client during shutdown", zap.Error(err))
	}
	return nil
}

// scrape reads every configured object in one batch. A timeout or transport
// error reports bacnet.device.up = 0 and starts the reconnect_on_failure
// backoff, so the device isn't polled again until it has passed. The UDP
// socket is kept, since it never contacts the device. An object whose
// Present_Value can't be read is skipped and counted as a partial scrape
// error; the values read are still emitted.
func (s *bacnetScraper) scrape(ctx context.Context) (pmetric.Metrics, error) {
	if err := s.lim.Acquire(ctx); err != nil {
		return pmetric.NewMetrics(), err
	}
	defer s.lim.Release()

	now := pcommon.NewTimestampFromTime(timeNow())
	var failures industrialscraper.Failures

	if err := s.sess.EnsureLive(ctx); err != nil {
		s.mb.RecordBacnetDeviceUpDataPoint(now, 0)
		failures.AddN(len(s.cfg.Objects), fmt.Errorf("device unreachable: %w", err))
		return s.emit(), failures.Err()
	}

	results, err := s.client.ReadObjects(ctx, s.cfg.Objects)
	if err != nil {
		s.sess.Backoff(err)
		s.mb.RecordBacnetDeviceUpDataPoint(now, 0)
		failures.AddN(len(s.cfg.Objects), fmt.Errorf("reading objects: %w", err))
		return s.emit(), failures.Err()
	}
	s.mb.RecordBacnetDeviceUpDataPoint(now, 1)

	for i, o := range s.cfg.Objects {
		r := results[i]
		if r.ValueErr != nil {
			failures.Add(fmt.Errorf("%s %d: %w", o.Type, o.Instance, r.ValueErr))
			continue
		}
		inst := int64(o.Instance)
		s.mb.RecordBacnetObjectValueDataPoint(now, r.Value, o.Type, inst, o.Name, r.Units)
		if !r.HasFlags {
			continue
		}
		for _, f := range []struct {
			set  bool
			flag metadata.AttributeBacnetStatusFlag
		}{
			{r.Flags.InAlarm, metadata.AttributeBacnetStatusFlagInAlarm},
			{r.Flags.Fault, metadata.AttributeBacnetStatusFlagFault},
			{r.Flags.Overridden, metadata.AttributeBacnetStatusFlagOverridden},
			{r.Flags.OutOfService, metadata.AttributeBacnetStatusFlagOutOfService},
		} {
			v := int64(0)
			if f.set {
				v = 1
			}
			s.mb.RecordBacnetObjectStatusDataPoint(now, v, o.Type, inst, o.Name, f.flag)
		}
	}
	return s.emit(), failures.Err()
}

func (s *bacnetScraper) emit() pmetric.Metrics {
	rb := s.mb.NewResourceBuilder()
	rb.SetBacnetDeviceAddress(s.cfg.address())
	rb.SetBacnetDeviceInstance(int64(s.cfg.DeviceInstance))
	if s.cfg.DeviceName != "" {
		rb.SetBacnetDeviceName(s.cfg.DeviceName)
	}
	return s.mb.Emit(metadata.WithResource(rb.Emit()))
}
