//go:build linux

package sysfssensorsreceiver

import (
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/scraper"
	"go.opentelemetry.io/collector/scraper/scraperhelper"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/metadata"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/sampler"
)

// newMetricsReceiver wires the scraper into a scraperhelper controller.
func newMetricsReceiver(cfg *Config, settings receiver.Settings, next consumer.Metrics) (receiver.Metrics, error) {
	s := newSysfsScraper(cfg, settings, sampler.RealClock())
	sc, err := scraper.NewMetrics(s.scrape, scraper.WithStart(s.start), scraper.WithShutdown(s.shutdown))
	if err != nil {
		return nil, err
	}
	return scraperhelper.NewMetricsController(&cfg.ControllerConfig, settings, next,
		scraperhelper.AddMetricsScraper(metadata.Type, sc))
}
