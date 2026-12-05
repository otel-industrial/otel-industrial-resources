//go:build interop

package bacnetreceiver

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/receiver/receivertest"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/bacnetreceiver/internal/metadata"
)

// peerFacts is what each interop peer can serve.
var peerFacts = map[string]struct {
	// rpm is false for a peer without ReadPropertyMultiple, which the
	// receiver must switch to ReadProperty after the timeout limit.
	rpm bool
	// flagged lists the fixtureObjects indexes that serve Status_Flags.
	flagged []int
}{
	"bacnet-stack": {rpm: true, flagged: []int{0, 1, 2, 3, 4, 5}},
	"bacpypes3":    {rpm: true, flagged: []int{0, 1, 2, 3, 4, 5}},
	// ulbios has no bit-string encoder; the wrapper serves Status_Flags
	// only on AI1 and AV1 through its generic object type.
	"ulbios":    {rpm: false, flagged: []int{0, 1}},
	"simulator": {rpm: true, flagged: []int{0, 1, 2, 3, 4, 5}},
}

// TestInterop reads the shared fixture from every peer in
// BACNET_INTEROP_PEERS (name=host:port,...).
func TestInterop(t *testing.T) {
	peers := os.Getenv("BACNET_INTEROP_PEERS")
	if peers == "" {
		t.Skip("BACNET_INTEROP_PEERS not set; run make interop")
	}
	for _, p := range strings.Split(peers, ",") {
		name, endpoint, ok := strings.Cut(p, "=")
		require.True(t, ok, "peer %q is not name=host:port", p)
		facts, ok := peerFacts[name]
		require.True(t, ok, "no facts for peer %q", name)
		t.Run(name, func(t *testing.T) {
			cfg := createDefaultConfig().(*Config)
			cfg.Endpoint = endpoint
			cfg.DeviceInstance = 1234
			cfg.RequestTimeout = 2 * time.Second
			cfg.RPMTimeoutsBeforeFallback = 3
			c := newWorldietyClient(cfg)
			require.NoError(t, c.Connect(context.Background()))
			t.Cleanup(func() { _ = c.Close(context.Background()) })

			// Four polls: a peer without RPM times out on it three times,
			// falling back each poll, then is switched for good.
			var res []objectResult
			for i := 0; i < 4; i++ {
				var err error
				res, err = c.ReadObjects(context.Background(), fixtureObjects)
				require.NoError(t, err, "poll %d", i+1)
			}
			assert.Equal(t, !facts.rpm, c.noRPM, "ReadProperty-only switch")

			require.Len(t, res, 6)
			want := []float64{-7.5, 42.25, 1, 0, 2, 3}
			for i, r := range res {
				require.NoError(t, r.ValueErr, "object %d", i)
				assert.InDelta(t, want[i], r.Value, 1e-9, "object %d", i)
			}
			assert.Equal(t, "degrees-celsius", res[0].Units)
			assert.Equal(t, "percent", res[1].Units)

			flagged := map[int]bool{}
			for _, i := range facts.flagged {
				flagged[i] = true
			}
			for i, r := range res {
				assert.Equal(t, flagged[i], r.HasFlags, "object %d Status_Flags", i)
			}
			assert.Equal(t, statusFlags{OutOfService: true}, res[0].Flags)
			assert.Equal(t, statusFlags{}, res[1].Flags)

			// One scrape through the scraper, so metrics come out too.
			scfg := *cfg
			scfg.RPMTimeoutsBeforeFallback = 0
			scfg.Objects = fixtureObjects
			s := newScraper(&scfg, receivertest.NewNopSettings(metadata.Type))
			t.Cleanup(func() { _ = s.shutdown(context.Background()) })
			md, err := s.scrape(context.Background())
			require.NoError(t, err)
			assert.Equal(t, 6, gauge(t, md, "bacnet.object.value").Len())
			assert.Equal(t, int64(1), gauge(t, md, "bacnet.device.up").At(0).IntValue())
		})
	}
}
