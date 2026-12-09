package ethernetipreceiver

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/danomagnum/gologix"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/receiver/receivertest"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/ethernetipreceiver/internal/metadata"
)

// startTestServer starts a gologix CIP server on its own loopback listeners
// and returns the TCP port. Each test gets its own server, so tests can run in
// parallel. Cleanup closes the TCP listener; gologix v0.44's Serve then
// returns and closes the UDP listener itself.
func startTestServer(t *testing.T, tagData map[string]any) uint {
	t.Helper()

	router := gologix.NewRouter()
	tags := &gologix.MapTagProvider{Data: tagData}
	path, err := gologix.ParsePath("1,0")
	require.NoError(t, err)
	router.Handle(path.Bytes(), tags)
	server := gologix.NewServer(router)

	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	udp, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)

	done := make(chan error, 1)
	go func() { done <- server.Serve(tcp, udp) }()
	t.Cleanup(func() {
		_ = tcp.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("gologix server did not stop after its listener closed")
		}
	})

	return uint(tcp.Addr().(*net.TCPAddr).Port)
}

// TestClientAgainstRealServer covers ReadTag for each atomic type and
// host/port handling against a real gologix.Server.
func TestClientAgainstRealServer(t *testing.T) {
	// The server encodes each Go type as the matching CIP type. It has no Go
	// type for USINT or ULINT; it sends byte as BYTE and uint64 as LWORD.
	port := startTestServer(t, map[string]any{
		"lrealtag": 3.14,
		"realtag":  float32(21.5),
		"sinttag":  int8(-8),
		"inttag":   int16(-1234),
		"dinttag":  int32(42),
		"linttag":  int64(-5_000_000_000),
		"uinttag":  uint16(65535),
		"udinttag": uint32(4_000_000_000),
		"bytetag":  byte(200),
		"lwordtag": uint64(1) << 40,
		"booltag":  true,
		"falsetag": false,
		"strtag":   "hello",
		"intbits":  int16(0b1000),
		"dintbits": int32(1 << 20),
		"sintbits": int8(0b0100),
	})

	t.Run("ReadTag atomic types", func(t *testing.T) {
		client := newGologixClient("127.0.0.1", port, 2*time.Second)
		require.NoError(t, client.Connect())

		tests := []struct {
			tag  string
			want float64
		}{
			{"lrealtag", 3.14},
			{"realtag", 21.5},
			{"sinttag", -8},
			{"inttag", -1234},
			{"dinttag", 42},
			{"linttag", -5_000_000_000},
			{"uinttag", 65535},
			{"udinttag", 4_000_000_000},
			{"bytetag", 200},
			{"lwordtag", 1 << 40},
			{"booltag", 1},
			{"falsetag", 0},
			// Bit tags read the bit, not the whole word.
			{"intbits.3", 1},
			{"intbits.2", 0},
			{"dintbits.20", 1},
			{"dintbits.3", 0},
			{"sintbits.2", 1},
			{"sintbits.3", 0},
		}

		for _, tt := range tests {
			t.Run(tt.tag, func(t *testing.T) {
				got, err := client.ReadTag(context.Background(), tt.tag)
				require.NoError(t, err)
				require.InDelta(t, tt.want, got, 0.0001)
			})
		}
	})

	t.Run("ReadTag rejects non-atomic and missing tags", func(t *testing.T) {
		client := newGologixClient("127.0.0.1", port, 2*time.Second)
		require.NoError(t, client.Connect())

		_, err := client.ReadTag(context.Background(), "strtag")
		assert.ErrorContains(t, err, `reading tag "strtag"`)
		_, err = client.ReadTag(context.Background(), "nosuchtag")
		assert.ErrorContains(t, err, `reading tag "nosuchtag"`)
	})

	t.Run("ReadTag rejects bits past the word or misplaced", func(t *testing.T) {
		client := newGologixClient("127.0.0.1", port, 2*time.Second)
		require.NoError(t, client.Connect())

		_, err := client.ReadTag(context.Background(), "intbits.20")
		assert.ErrorContains(t, err, "past the 16-bit width")
		_, err = client.ReadTag(context.Background(), "intbits.-1")
		assert.ErrorContains(t, err, "must be 0 to 31")
		_, err = client.ReadTag(context.Background(), "realtag.3")
		assert.ErrorContains(t, err, "needs an integer tag")
	})

	t.Run("ReadTag and Ping honor a cancelled context", func(t *testing.T) {
		client := newGologixClient("127.0.0.1", port, 2*time.Second)
		require.NoError(t, client.Connect())

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := client.ReadTag(ctx, "dinttag")
		assert.ErrorIs(t, err, context.Canceled)
		assert.ErrorIs(t, client.Ping(ctx), context.Canceled)
	})

	t.Run("unset port keeps the gologix default", func(t *testing.T) {
		client := newGologixClient("127.0.0.1", 0, 2*time.Second)
		assert.Equal(t, uint(44818), client.client.Controller.Port)
	})

	t.Run("host formats", func(t *testing.T) {
		tests := []struct {
			name    string
			host    string
			port    uint
			wantErr bool
		}{
			{name: "IP literal", host: "127.0.0.1", port: port},
			{name: "hostname", host: "localhost", port: port},
			// Port is applied, not silently ignored: nothing listens here.
			{name: "other port is respected", host: "127.0.0.1", port: closedPort(t), wantErr: true},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				client := newGologixClient(tt.host, tt.port, 2*time.Second)
				err := client.Connect()
				if tt.wantErr {
					require.Error(t, err)
				} else {
					require.NoError(t, err)
				}
			})
		}
	})

	t.Run("Port wins over a port in host", func(t *testing.T) {
		// Host should not carry a port; Port is the separate field. Since
		// gologix v0.44, NewClient splits a port out of host, and the
		// configured Port then replaces it, so the device is still dialed
		// on Port.
		client := newGologixClient(fmt.Sprintf("127.0.0.1:%d", closedPort(t)), port, 2*time.Second)
		require.NoError(t, client.Connect())
	})
}

// closedPort returns a local TCP port with nothing listening on it.
func closedPort(t *testing.T) uint {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	require.NoError(t, ln.Close())
	return uint(port)
}

func TestParseBitTag(t *testing.T) {
	type result struct {
		bit    int
		isBit  bool
		hasErr bool
	}
	for tag, want := range map[string]result{
		"Status.0":         {0, true, false},
		"Status.3":         {3, true, false},
		"Status.31":        {31, true, false},
		"Status.32":        {}, // past gologix's 0–31 range: sent as a member name
		"Motor.Speed":      {}, // UDT member, not a bit
		"Motor.Status.3":   {3, true, false},
		"Status":           {},
		"Status.":          {},
		"Program:Main.X.7": {7, true, false},
		"Arr[2].5":         {5, true, false},
		"Status.-1":        {hasErr: true}, // gologix would read Status
		"Motor.3.Speed":    {hasErr: true}, // gologix would read Motor.Speed
		"3":                {hasErr: true},
	} {
		bit, isBit, err := parseBitTag(tag)
		assert.Equal(t, want, result{bit, isBit, err != nil}, tag)
	}
}

func TestBitOf(t *testing.T) {
	got, err := bitOf(int8(-128), 7) // sign bit of a SINT
	require.NoError(t, err)
	assert.Equal(t, 1.0, got)
	got, err = bitOf(uint64(1)<<63, 63)
	require.NoError(t, err)
	assert.Equal(t, 1.0, got)
	_, err = bitOf(int16(1), 16)
	assert.ErrorContains(t, err, "past the 16-bit width")
	_, err = bitOf(true, 0)
	assert.ErrorContains(t, err, "needs an integer tag")
}

// Regression for #54: after a failed Connect, gologix has no socket, and
// calling ListIdentity on it panicked.
func TestClientUnreachableDoesNotPanic(t *testing.T) {
	c := newGologixClient("127.0.0.1", closedPort(t), 200*time.Millisecond)
	require.Error(t, c.Connect())

	require.NotPanics(t, func() { assert.ErrorContains(t, c.Ping(context.Background()), "not connected") })
	require.NotPanics(t, func() {
		_, err := c.ReadTag(context.Background(), "anytag")
		assert.Error(t, err)
	})
	require.NotPanics(t, func() { _ = c.Disconnect() })
}

// The same crash through the scraper, with the real client: start while the
// device is down, then keep scraping.
func TestScrapeWithUnreachableDeviceDoesNotPanic(t *testing.T) {
	cfg := createDefaultConfig().(*Config)
	cfg.Host = "127.0.0.1"
	cfg.Port = closedPort(t)
	cfg.RequestTimeout = 200 * time.Millisecond
	cfg.Tags = []string{"TagA"}
	cfg.ReconnectOnFailure.Enabled = false // dial on every scrape

	s := newScraper(cfg, receivertest.NewNopSettings(metadata.Type))
	for range 2 {
		require.NotPanics(t, func() {
			md, _ := s.scrape(context.Background())
			if assert.Equal(t, 1, md.DataPointCount(), "only ethernetip.device.up") {
				dp := md.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0).Gauge().DataPoints().At(0)
				assert.Equal(t, int64(0), dp.IntValue(), "device.up while unreachable")
			}
		})
	}
	require.NoError(t, s.shutdown(context.Background()))
}
