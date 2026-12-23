package bacnetreceiver

import (
	"bytes"
	"context"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/worldiety/bacnet/apdu"
	"github.com/worldiety/bacnet/bip"
	"github.com/worldiety/bacnet/common/netprim"
	"github.com/worldiety/bacnet/common/types"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// loggerChildEnv makes this test binary act as the child process of
// TestLibraryLoggerIsDebugOnly.
const loggerChildEnv = "BACNET_LIBRARY_LOGGER_CHILD"

// childLogs collects the library's lines in the child process.
var childLogs *observer.ObservedLogs

// init sets the library logger before any test builds a runtime. The global
// can be set only once per process, so the child process installs an
// observer and every other run installs a no-op logger. TestMain is
// generated (goleak), so this lives in init.
func init() {
	if os.Getenv(loggerChildEnv) == "1" {
		core, logs := observer.New(zap.DebugLevel)
		childLogs = logs
		setLibraryLogger(zap.New(core))
		return
	}
	setLibraryLogger(zap.NewNop())
}

func testOID(t *testing.T, typ types.ObjectType, instance uint32) types.ObjectIdentifier {
	t.Helper()
	id, err := types.NewObjectIdentifier(typ, instance)
	require.NoError(t, err)
	return id
}

// silentPeer is a UDP socket that counts datagrams and never answers.
type silentPeer struct {
	conn *net.UDPConn
	n    atomic.Int64
}

func newSilentPeer(t *testing.T) *silentPeer {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	p := &silentPeer{conn: c}
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 2048)
		for {
			if _, _, err := c.ReadFromUDP(buf); err != nil {
				return
			}
			p.n.Add(1)
		}
	}()
	t.Cleanup(func() { _ = c.Close(); <-done })
	return p
}

func (p *silentPeer) addrPort() netip.AddrPort {
	return netip.MustParseAddrPort(p.conn.LocalAddr().String())
}

func (p *silentPeer) dst() netprim.Address { return netprim.NewAddressFromAddrPort(p.addrPort()) }

func (p *silentPeer) requests() int64 { return p.n.Load() }

func readPV(ctx context.Context, t *testing.T, c apdu.Client, dst netprim.Address) error {
	t.Helper()
	return readPVOf(ctx, c, dst, testOID(t, types.ObjectTypeAnalogValue, 1))
}

// readPVOf reads id's Present_Value. It takes no *testing.T, so it is safe
// to call off the test goroutine.
func readPVOf(ctx context.Context, c apdu.Client, dst netprim.Address, id types.ObjectIdentifier) error {
	_, err := c.ReadProperty(ctx, dst, apdu.ReadPropertyRequest{
		ObjectIdentifier:   id,
		PropertyIdentifier: types.PropertyIdentifierPresentValue,
	})
	return err
}

func TestLibraryRuntimeUsesEphemeralPort(t *testing.T) {
	r, err := newLibraryRuntime(time.Second, testDst)
	require.NoError(t, err)
	port := r.localPort()
	assert.NotZero(t, port)
	assert.NotEqual(t, 47808, port)
	require.NoError(t, r.Close())

	// Close releases the socket.
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: port})
	require.NoError(t, err)
	require.NoError(t, c.Close())
}

func TestLibraryRuntimeCloseIsIdempotent(t *testing.T) {
	r, err := newLibraryRuntime(time.Second, testDst)
	require.NoError(t, err)

	// Two concurrent callers, then a late third: none may block, and every
	// call reports the same result.
	errs := make(chan error, 3)
	for i := 0; i < 2; i++ {
		go func() { errs <- r.Close() }()
	}
	var got atomic.Int32
	var results []error
	require.Eventually(t, func() bool {
		for {
			select {
			case e := <-errs:
				results = append(results, e)
				got.Add(1)
			default:
				return got.Load() == 2
			}
		}
	}, 5*time.Second, 10*time.Millisecond, "concurrent Close calls must return")

	go func() { errs <- r.Close() }()
	require.Eventually(t, func() bool {
		select {
		case e := <-errs:
			results = append(results, e)
			return true
		default:
			return false
		}
	}, 5*time.Second, 10*time.Millisecond, "a later Close must return")

	for _, e := range results {
		require.NoError(t, e)
	}
}

func TestLibraryRuntimeTimesOutWithoutRetries(t *testing.T) {
	peer := newSilentPeer(t)
	r, err := newLibraryRuntime(200*time.Millisecond, peer.addrPort())
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close() })

	err = readPV(context.Background(), t, r.client(), peer.dst())
	require.ErrorIs(t, err, apdu.ErrAPDUTimeout)
	require.Eventually(t, func() bool { return peer.requests() == 1 }, time.Second, 10*time.Millisecond)
	require.Never(t, func() bool { return peer.requests() > 1 }, 600*time.Millisecond, 50*time.Millisecond,
		"the poll interval is the retry, so the library must not resend")
}

// TestDeviceConnPassesValidFramesFromDeviceIP checks the filter in front of the
// library's receive loop, which checks the source IP only. A malformed frame
// from the device's IP is dropped, and well-formed frames from that IP pass,
// whatever the port. Matching a reply to its request by port is the
// library's job, not the filter's.
func TestDeviceConnPassesValidFramesFromDeviceIP(t *testing.T) {
	own := listenLoopback(t)
	device := listenLoopback(t)
	devicePort2 := listenLoopback(t) // the device's IP, another port
	to := own.LocalAddr().(*net.UDPAddr)
	send := func(from *net.UDPConn, b []byte) {
		_, err := from.WriteToUDP(b, to)
		require.NoError(t, err)
	}
	send(device, testFrame[:5]) // declares 6 octets, carries 5
	send(devicePort2, testFrame)
	send(device, testFrame)

	c := newDeviceConn(own, netip.MustParseAddrPort(device.LocalAddr().String()).Addr())
	buf := make([]byte, 64)
	// A wrong filter would drop a frame and block; the deadline turns that
	// into a failure.
	require.NoError(t, own.SetReadDeadline(time.Now().Add(5*time.Second)))
	for _, want := range []*net.UDPConn{devicePort2, device} {
		n, from, err := c.ReadFromUDPAddrPort(buf)
		require.NoError(t, err)
		assert.Equal(t, netip.MustParseAddrPort(want.LocalAddr().String()), from)
		assert.Equal(t, testFrame, buf[:n])
	}

	// A closed socket still ends the read, so shutdown works.
	require.NoError(t, c.Close())
	_, _, err := c.ReadFromUDPAddrPort(buf)
	require.ErrorIs(t, err, net.ErrClosed)
}

// TestDeviceConnDropsOtherIPs sends a well-formed frame from an IP other
// than the device's, then one from the device, and checks only the device's
// is returned. The device's frame doubles as a positive control: it proves
// the read was live, so a foreign frame that was lost in transit can't pass
// as dropped.
//
// A second source IP needs a second loopback address. Linux answers on all
// of 127/8, so the foreign sender binds 127.0.0.2. Hosts without that alias
// (macOS by default) fall back to a device on TEST-NET 192.0.2.1 with the
// foreign frame from 127.0.0.1. Nothing can be sent from 192.0.2.1, so that
// fallback has no positive control: it shows only that nothing got through
// before the deadline, and logs that the control was skipped.
func TestDeviceConnDropsOtherIPs(t *testing.T) {
	own := listenLoopback(t)
	to := own.LocalAddr().(*net.UDPAddr)
	foreign, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 2)})
	if err != nil {
		t.Logf("no positive control: 127.0.0.2 can't be bound here (%v), so only "+
			"\"nothing from a foreign IP got through\" is checked", err)
		sender := listenLoopback(t)
		_, err = sender.WriteToUDP(testFrame, to)
		require.NoError(t, err)
		c := newDeviceConn(own, netip.MustParseAddr("192.0.2.1"))
		require.NoError(t, own.SetReadDeadline(time.Now().Add(300*time.Millisecond)))
		_, from, err := c.ReadFromUDPAddrPort(make([]byte, 64))
		require.ErrorIs(t, err, os.ErrDeadlineExceeded, "a frame from %v got through", from)
		return
	}
	t.Cleanup(func() { _ = foreign.Close() })
	device := listenLoopback(t)
	deviceFrame := []byte{0x81, 0x0a, 0x00, 0x07, 0x01, 0x00, 0x42} // differs from testFrame
	_, err = foreign.WriteToUDP(testFrame, to)
	require.NoError(t, err)
	_, err = device.WriteToUDP(deviceFrame, to)
	require.NoError(t, err)

	c := newDeviceConn(own, netip.MustParseAddrPort(device.LocalAddr().String()).Addr())
	require.NoError(t, own.SetReadDeadline(time.Now().Add(5*time.Second)))
	buf := make([]byte, 64)
	n, from, err := c.ReadFromUDPAddrPort(buf)
	require.NoError(t, err, "the device's frame must arrive")
	assert.Equal(t, netip.MustParseAddrPort(device.LocalAddr().String()), from, "the first frame returned must be the device's")
	assert.Equal(t, deviceFrame, buf[:n])
}

// testFrame is a well-formed BVLC Original-Unicast-NPDU.
var testFrame = []byte{0x81, 0x0a, 0x00, 0x06, 0x01, 0x00}

func listenLoopback(t *testing.T) *net.UDPConn {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// TestLibraryLoggerChild runs only as the child of TestLibraryLoggerIsDebugOnly.
func TestLibraryLoggerChild(t *testing.T) {
	if os.Getenv(loggerChildEnv) != "1" {
		t.Skip("runs only as the child of TestLibraryLoggerIsDebugOnly")
	}
	peer := newSilentPeer(t)
	r, err := newLibraryRuntime(200*time.Millisecond, peer.addrPort())
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close() })

	require.ErrorIs(t, readPV(context.Background(), t, r.client(), peer.dst()), apdu.ErrAPDUTimeout)
	require.NotZero(t, childLogs.Len(), "the library logged nothing, so this test proves nothing")
	for _, e := range childLogs.All() {
		assert.Equal(t, zap.DebugLevel, e.Level, "library line %q", e.Message)
	}
}

// TestLibraryLoggerIsDebugOnly checks, in a child process, that the library
// writes nothing to stdout or stderr and that its lines reach our logger at
// DEBUG. The library's stock logger writes to stdout, and its global can be
// set only once per process, hence the child.
func TestLibraryLoggerIsDebugOnly(t *testing.T) {
	exe, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.Command(exe, "-test.run=^TestLibraryLoggerChild$", "-test.count=1")
	cmd.Env = append(os.Environ(), loggerChildEnv+"=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	require.NoError(t, cmd.Run(), "child failed:\nstdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
	// The test binary prints PASS, and a coverage build adds its own
	// "coverage:" line. Anything else came from the library.
	lines := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
	assert.Equal(t, "PASS", lines[0])
	for _, l := range lines[1:] {
		assert.True(t, strings.HasPrefix(l, "coverage: "), "unexpected stdout line %q", l)
	}
	assert.Empty(t, stderr.String())
}

// TestLibraryRuntimeCloseReportsEarlyStop ends the receive loop with a read
// error before Close, and checks stopped reports it and Close returns the
// error the loop ended with.
func TestLibraryRuntimeCloseReportsEarlyStop(t *testing.T) {
	r, err := newLibraryRuntime(time.Second, testDst)
	require.NoError(t, err)
	assert.False(t, r.stopped())
	require.NoError(t, r.conn.Close())
	require.Eventually(t, r.stopped, 5*time.Second, 10*time.Millisecond)
	require.ErrorIs(t, r.Close(), bip.ErrReadFailure)
}
