package bvlcconn

import (
	"io"
	"log/slog"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	baclog "github.com/worldiety/bacnet/common/log"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	// Set before any read; the library reads it unsynchronized.
	baclog.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	goleak.VerifyTestMain(m)
}

func listen(t *testing.T) *net.UDPConn {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// With no allow function every sender is passed on, and only datagrams the
// library can't decode are dropped.
func TestConnWithoutAllowDropsOnlyUndecodable(t *testing.T) {
	own, a, b := listen(t), listen(t), listen(t)
	to := own.LocalAddr().(*net.UDPAddr)
	frame := []byte{0x81, 0x0a, 0x00, 0x06, 0x01, 0x00} // Original-Unicast-NPDU
	for _, d := range []struct {
		from *net.UDPConn
		b    []byte
	}{{a, []byte("hello")}, {a, frame}, {b, frame[:5]}, {b, frame}} {
		_, err := d.from.WriteToUDP(d.b, to)
		require.NoError(t, err)
	}

	c := New(own, nil)
	// A wrong filter would drop a frame and block; the deadline turns that
	// into a failure.
	require.NoError(t, own.SetReadDeadline(time.Now().Add(5*time.Second)))
	buf := make([]byte, 64)
	for _, want := range []*net.UDPConn{a, b} {
		n, from, err := c.ReadFromUDPAddrPort(buf)
		require.NoError(t, err)
		assert.Equal(t, netip.MustParseAddrPort(want.LocalAddr().String()), from)
		assert.Equal(t, frame, buf[:n])
	}

	_, err := c.WriteToUDPAddrPort(frame, netip.MustParseAddrPort(a.LocalAddr().String()))
	require.NoError(t, err)
	require.NoError(t, c.Close())
	_, _, err = c.ReadFromUDPAddrPort(buf)
	require.ErrorIs(t, err, net.ErrClosed)
}
