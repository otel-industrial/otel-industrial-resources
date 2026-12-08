package bacnetreceiver

import (
	"context"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/bacnetreceiver/internal/bacnettest"
)

var fixtureObjects = []ObjectConfig{
	{Type: "analog-input", Instance: 1},
	{Type: "analog-value", Instance: 1},
	{Type: "binary-input", Instance: 1},
	{Type: "binary-value", Instance: 1},
	{Type: "multi-state-input", Instance: 1},
	{Type: "multi-state-value", Instance: 1},
}

func wireClient(t *testing.T, endpoint string) *worldietyClient {
	t.Helper()
	cfg := createDefaultConfig().(*Config)
	cfg.Endpoint = endpoint
	cfg.RequestTimeout = 2 * time.Second
	c := newWorldietyClient(cfg)
	require.NoError(t, c.Connect(context.Background()))
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	return c
}

func startDevice(t *testing.T, addr string) *bacnettest.Device {
	t.Helper()
	d, err := bacnettest.NewDevice(addr, bacnettest.Fixture())
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func assertFixture(t *testing.T, res []objectResult) {
	t.Helper()
	require.Len(t, res, 6)
	for _, r := range res {
		require.NoError(t, r.ValueErr)
		require.True(t, r.HasFlags)
	}
	assert.InDelta(t, -7.5, res[0].Value, 1e-9)
	assert.Equal(t, statusFlags{OutOfService: true}, res[0].Flags)
	assert.Equal(t, "degrees-celsius", res[0].Units)
	assert.InDelta(t, 42.25, res[1].Value, 1e-9)
	assert.Equal(t, "percent", res[1].Units)
	assert.InDelta(t, 1, res[2].Value, 0)
	assert.InDelta(t, 0, res[3].Value, 0)
	assert.InDelta(t, 2, res[4].Value, 0)
	assert.InDelta(t, 3, res[5].Value, 0)
}

func TestWireReadsFixture(t *testing.T) {
	d := startDevice(t, "127.0.0.1:0")
	res, err := wireClient(t, d.Addr()).ReadObjects(context.Background(), fixtureObjects)
	require.NoError(t, err)
	assertFixture(t, res)
}

func TestWireUnknownObjectSkipsOnlyThatObject(t *testing.T) {
	d := startDevice(t, "127.0.0.1:0")
	objs := append([]ObjectConfig{{Type: "analog-value", Instance: 999}}, fixtureObjects...)
	res, err := wireClient(t, d.Addr()).ReadObjects(context.Background(), objs)
	require.NoError(t, err)
	assert.Error(t, res[0].ValueErr)
	assertFixture(t, res[1:])
}

func TestWireConcurrentClients(t *testing.T) {
	d := startDevice(t, "127.0.0.1:0")
	clients := []*worldietyClient{wireClient(t, d.Addr()), wireClient(t, d.Addr())}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	for _, c := range clients {
		for g := 0; g < 8; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 25; i++ {
					res, err := c.ReadObjects(context.Background(), fixtureObjects)
					if err == nil && (len(res) != 6 || res[1].Value != 42.25) {
						err = assert.AnError
					}
					if err != nil {
						mu.Lock()
						errs = append(errs, err)
						mu.Unlock()
					}
				}
			}()
		}
	}
	wg.Wait()
	assert.Empty(t, errs)
}

// localAddr is the address of the client's own UDP socket.
func localAddr(t *testing.T, c *worldietyClient) string {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	rr, ok := c.r.(runtimeReader)
	require.True(t, ok, "the client has no library runtime")
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(rr.rt.localPort()))
}

// TestWireSurvivesStrayDatagrams sends the client's socket datagrams that are
// not BACnet/IP, one from another socket and one from the device's own
// address, and checks the next poll still reads the device. The library's
// receive loop ends on the first datagram it can't decode.
func TestWireSurvivesStrayDatagrams(t *testing.T) {
	d := startDevice(t, "127.0.0.1:0")
	c := wireClient(t, d.Addr())
	_, err := c.ReadObjects(context.Background(), fixtureObjects)
	require.NoError(t, err)

	local := localAddr(t, c)
	stranger, err := net.Dial("udp4", local)
	require.NoError(t, err)
	t.Cleanup(func() { _ = stranger.Close() })
	_, err = stranger.Write([]byte("hello"))
	require.NoError(t, err)
	// A BVLC header that declares 9 octets on a 5-octet datagram.
	require.NoError(t, d.SendRaw(local, []byte{0x81, 0x0a, 0x00, 0x09, 0x01}))

	res, err := c.ReadObjects(context.Background(), fixtureObjects)
	require.NoError(t, err)
	assertFixture(t, res)
}

// TestWireReopensAfterReceiveLoopStops ends the library's receive loop by
// closing the socket under it, as a read error would, and checks the client
// reports a failed poll, then opens a new socket and reads the device again.
func TestWireReopensAfterReceiveLoopStops(t *testing.T) {
	d := startDevice(t, "127.0.0.1:0")
	c := wireClient(t, d.Addr())
	_, err := c.ReadObjects(context.Background(), fixtureObjects)
	require.NoError(t, err)
	before := localAddr(t, c)

	c.mu.Lock()
	require.NoError(t, c.r.(runtimeReader).rt.conn.Close())
	c.mu.Unlock()

	var failed []error
	var res []objectResult
	require.Eventually(t, func() bool {
		r, err := c.ReadObjects(context.Background(), fixtureObjects)
		if err != nil {
			failed = append(failed, err)
			return false
		}
		res = r
		return true
	}, 10*time.Second, 10*time.Millisecond, "the client never recovered")
	assertFixture(t, res)
	require.NotEmpty(t, failed, "the stop must be reported as a failed poll")
	assert.ErrorContains(t, failed[len(failed)-1], "receive loop stopped")
	assert.NotEqual(t, before, localAddr(t, c), "a new socket is opened")
}

// TestWireCoexistsWithPortOwner runs the device on UDP 47808, the standard
// BACnet port, and checks the client still reads it from its own port.
func TestWireCoexistsWithPortOwner(t *testing.T) {
	probe, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 47808})
	if err != nil {
		t.Skipf("127.0.0.1:47808 is in use on this host: %v", err)
	}
	require.NoError(t, probe.Close())
	d := startDevice(t, "127.0.0.1:47808")
	res, err := wireClient(t, d.Addr()).ReadObjects(context.Background(), fixtureObjects)
	require.NoError(t, err)
	assertFixture(t, res)
}

// TestWireFollowsMovedDevice moves the device to a new address, as a changed
// DNS record would, and checks the poll that fails on the old address makes
// the client resolve again, so the next poll reads the device at the new one.
func TestWireFollowsMovedDevice(t *testing.T) {
	oldDev := startDevice(t, "127.0.0.1:0")
	newDev := startDevice(t, "127.0.0.1:0")
	cfg := createDefaultConfig().(*Config)
	cfg.Endpoint = "bacnet-device.invalid"
	cfg.RequestTimeout = 200 * time.Millisecond
	c := newWorldietyClient(cfg)
	var mu sync.Mutex
	current := oldDev.Addr()
	c.resolve = func(context.Context) ([]netip.AddrPort, error) {
		mu.Lock()
		defer mu.Unlock()
		a, err := netip.ParseAddrPort(current)
		return []netip.AddrPort{a}, err
	}
	require.NoError(t, c.Connect(context.Background()))
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	_, err := c.ReadObjects(context.Background(), fixtureObjects)
	require.NoError(t, err)

	require.NoError(t, oldDev.Close())
	mu.Lock()
	current = newDev.Addr()
	mu.Unlock()
	_, err = c.ReadObjects(context.Background(), fixtureObjects)
	require.Error(t, err, "the old address no longer answers")

	res, err := c.ReadObjects(context.Background(), fixtureObjects)
	require.NoError(t, err)
	assertFixture(t, res)
}
