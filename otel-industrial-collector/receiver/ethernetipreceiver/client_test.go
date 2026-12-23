package ethernetipreceiver

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/danomagnum/gologix"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/receiver/receivertest"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/ethernetipreceiver/internal/metadata"
)

// startTestServer starts a gologix CIP server on the fixed EtherNet/IP ports
// (44818/2222 — gologix.Server does not support a configurable bind address),
// seeded with the given tags.
//
// gologix.Server has no clean shutdown path: its accept loop retries forever
// on any Accept() error (including "closed network connection"), so Serve()
// never returns once started. We deliberately leak the server goroutines and
// listener for the life of the test binary rather than trying to synchronize
// on an exit that will never happen; see the tests.goleak.ignore entries in
// metadata.yaml, which mdatagen turns into goleak.IgnoreAnyFunction calls in
// generated_package_test.go.
//
// Because the ports are fixed, only one such server may run per test binary.
func startTestServer(t *testing.T, tagData map[string]any) {
	t.Helper()

	router := gologix.NewRouter()
	tags := &gologix.MapTagProvider{Data: tagData}

	path, err := gologix.ParsePath("1,0")
	require.NoError(t, err)
	router.Handle(path.Bytes(), tags)

	server := gologix.NewServer(router)
	// A fixed identity instead of gologix's random serial number. The types
	// are the ones gologix's ListIdentity reply expects.
	server.Attributes[1] = int16(1)           // Vendor ID: Rockwell Automation/Allen-Bradley
	server.Attributes[3] = int16(166)         // Product Code
	server.Attributes[4] = int16(0x0B21)      // Revision: major 33 (0x21), minor 11 (0x0B)
	server.Attributes[6] = uint32(0x00C0FFEE) // Serial Number
	server.Attributes[7] = "1769-L33ER"       // Product Name

	go func() {
		_ = server.Serve()
	}()

	// Poll until the server accepts connections, rather than a fixed sleep.
	// Deliberately do not call Disconnect() on the probe: gologix.Client's
	// Disconnect can block for several seconds waiting on a response the
	// server side may never send once torn down, and this is just a
	// throwaway liveness probe.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		probe := gologix.NewClient("127.0.0.1")
		if err := probe.Connect(); err == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("test server did not become ready in time")
}

// TestClientAgainstRealServer covers ReadTag for each atomic type and
// host/port handling against a single shared real gologix.Server instance
// (the server's fixed ports and lack of clean shutdown make running more
// than one instance per test binary unreliable).
func TestClientAgainstRealServer(t *testing.T) {
	// The server encodes each Go type as the matching CIP type. It has no Go
	// type for USINT or ULINT; it sends byte as BYTE and uint64 as LWORD.
	startTestServer(t, map[string]any{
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
		client := newGologixClient("127.0.0.1", 44818, 2*time.Second)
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
				got, err := client.ReadTag(tt.tag)
				require.NoError(t, err)
				require.InDelta(t, tt.want, got, 0.0001)
			})
		}
	})

	t.Run("ReadTag rejects non-atomic and missing tags", func(t *testing.T) {
		client := newGologixClient("127.0.0.1", 44818, 2*time.Second)
		require.NoError(t, client.Connect())

		_, err := client.ReadTag("strtag")
		assert.ErrorContains(t, err, `reading tag "strtag"`)
		_, err = client.ReadTag("nosuchtag")
		assert.ErrorContains(t, err, `reading tag "nosuchtag"`)
	})

	t.Run("ReadTag rejects bits past the word or misplaced", func(t *testing.T) {
		client := newGologixClient("127.0.0.1", 44818, 2*time.Second)
		require.NoError(t, client.Connect())

		_, err := client.ReadTag("intbits.20")
		assert.ErrorContains(t, err, "past the 16-bit width")
		_, err = client.ReadTag("intbits.-1")
		assert.ErrorContains(t, err, "must be 0 to 31")
		_, err = client.ReadTag("realtag.3")
		assert.ErrorContains(t, err, "needs an integer tag")
	})

	t.Run("Identity reads the Identity Object", func(t *testing.T) {
		client := newGologixClient("127.0.0.1", 44818, 2*time.Second)
		require.NoError(t, client.Connect())

		// gologix's server answers attribute 7 with a 4-byte length instead of
		// a CIP SHORT_STRING, so its product name decodes wrong here; real
		// controllers send a SHORT_STRING, covered by TestShortString.
		id, err := client.Identity()
		require.NoError(t, err)
		assert.Equal(t, "Rockwell Automation/Allen-Bradley", id.Manufacturer)
		assert.Equal(t, "166", id.ProductCode)
		assert.Equal(t, "33.11", id.Revision)
		assert.Equal(t, "00C0FFEE", id.SerialNumber)
	})

	t.Run("host formats", func(t *testing.T) {
		tests := []struct {
			name    string
			host    string
			port    uint
			wantErr bool
		}{
			{name: "IP literal", host: "127.0.0.1", port: 44818},
			{name: "hostname", host: "localhost", port: 44818},
			// port: 0 means "unset" - newGologixClient should leave
			// gologix's own default (44818) in place rather than
			// overriding it, so this should still connect.
			{name: "unset port falls back to default", host: "127.0.0.1", port: 0},
			// The test server only listens on 44818. Explicitly
			// requesting a different port should fail to connect -
			// proving Port is actually applied, not silently ignored.
			{name: "non-default port is respected", host: "127.0.0.1", port: 44819, wantErr: true},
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

	t.Run("host must not include a port", func(t *testing.T) {
		// A host string with an embedded port is not a supported
		// configuration: Port is a separate field, and gologix treats
		// the combined string as the dial address, producing a
		// doubled/invalid port when Port is also set.
		client := newGologixClient("127.0.0.1:44818", 44818, 2*time.Second)
		require.Error(t, client.Connect())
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

func TestVendorName(t *testing.T) {
	assert.Equal(t, "Rockwell Automation/Allen-Bradley", vendorName(1))
	assert.Equal(t, "vendor 65000", vendorName(65000))
}

func TestReplyStatus(t *testing.T) {
	// Sequence count, service, reserved, general status, additional status size.
	assert.NoError(t, replyStatus(&gologix.CIPItem{Data: []byte{1, 0, 0x8E, 0, 0x00, 0, 0x2A}}))
	assert.ErrorContains(t, replyStatus(&gologix.CIPItem{Data: []byte{1, 0, 0x8E, 0, 0x14, 0}}), "CIP status")
	assert.ErrorContains(t, replyStatus(&gologix.CIPItem{Data: []byte{1, 0, 0x8E}}), "too short")
}

func TestShortString(t *testing.T) {
	got, err := shortString(&gologix.CIPItem{Data: []byte{10, '1', '7', '6', '9', '-', 'L', '3', '3', 'E', 'R'}})
	require.NoError(t, err)
	assert.Equal(t, "1769-L33ER", got)

	_, err = shortString(&gologix.CIPItem{Data: []byte{5, 'S', 'H'}})
	assert.Error(t, err, "length past the data")
	_, err = shortString(&gologix.CIPItem{})
	assert.Error(t, err, "no length byte")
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

	require.NotPanics(t, func() { assert.ErrorContains(t, c.Ping(), "not connected") })
	require.NotPanics(t, func() {
		_, err := c.ReadTag("anytag")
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
