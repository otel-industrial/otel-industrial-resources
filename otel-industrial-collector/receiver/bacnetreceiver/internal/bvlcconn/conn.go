// Package bvlcconn wraps a UDP socket for the worldiety BACnet runtime. The
// runtime's receive loop ends for good on the first datagram it can't decode,
// so the wrapper keeps such datagrams from ever reaching it.
package bvlcconn

import (
	"net"
	"net/netip"

	"github.com/worldiety/bacnet/bip"
	baclog "github.com/worldiety/bacnet/common/log"
)

// Conn is a bip.DatagramConn that passes on only datagrams from an allowed
// source IP that the library's own frame decoder (bip.DecodeFrame) accepts,
// and drops the rest. Read errors pass through unchanged, so closing the
// socket still ends the runtime's loop.
type Conn struct {
	conn  *net.UDPConn
	allow func(netip.Addr) bool
}

// New wraps conn. allow decides, by unmapped source IP, which senders are
// passed on; nil passes on every sender.
func New(conn *net.UDPConn, allow func(netip.Addr) bool) *Conn {
	return &Conn{conn: conn, allow: allow}
}

// ReadFromUDPAddrPort returns the next datagram that passes the filter.
func (c *Conn) ReadFromUDPAddrPort(p []byte) (int, netip.AddrPort, error) {
	for {
		n, from, err := c.conn.ReadFromUDPAddrPort(p)
		if err != nil {
			return n, from, err
		}
		if c.allow != nil && !c.allow(from.Addr().Unmap()) {
			baclog.Logger.Debug("dropped a datagram from a sender that is not allowed", "from", from, "bytes", n)
			continue
		}
		// A datagram longer than p arrives cut short, so its BVLC length
		// doesn't match and it is dropped here too.
		if _, err := bip.DecodeFrame(p[:n]); err != nil {
			baclog.Logger.Debug("dropped a datagram that is not BACnet/IP", "from", from, "error", err, "bytes", n)
			continue
		}
		return n, from, nil
	}
}

// WriteToUDPAddrPort sends one datagram.
func (c *Conn) WriteToUDPAddrPort(p []byte, addr netip.AddrPort) (int, error) {
	return c.conn.WriteToUDPAddrPort(p, addr)
}

// Close closes the socket.
func (c *Conn) Close() error { return c.conn.Close() }
