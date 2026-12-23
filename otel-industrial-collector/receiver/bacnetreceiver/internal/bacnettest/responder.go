package bacnettest

import (
	"net"
	"sync"
	"sync/atomic"
)

// Mode is how a Responder answers every confirmed request.
type Mode int

const (
	ModeSilent Mode = iota
	ModeReject
	ModeError
	ModeAbort
	// ModeMalformedACK answers a ComplexACK whose payload is a truncated
	// object identifier.
	ModeMalformedACK
)

// Responder is a BACnet/IP peer written from the raw frame layout, with no
// BACnet library, so a decoding bug can't hide behind the same library on
// both ends. It answers every confirmed request the same way.
type Responder struct {
	conn      *net.UDPConn
	mode      Mode
	reason    byte
	errClass  byte
	errCode   byte
	requests  atomic.Int64
	mu        sync.Mutex
	headers   []byte
	done      chan struct{}
	closeOnce sync.Once
	closeErr  error
}

// NewResponder listens on 127.0.0.1 on a free port.
func NewResponder(mode Mode, reason, errClass, errCode byte) (*Responder, error) {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return nil, err
	}
	r := &Responder{conn: c, mode: mode, reason: reason, errClass: errClass, errCode: errCode, done: make(chan struct{})}
	go r.loop()
	return r, nil
}

// Addr is the address the responder listens on.
func (r *Responder) Addr() string { return r.conn.LocalAddr().String() }

// Requests is the number of confirmed requests received.
func (r *Responder) Requests() int64 { return r.requests.Load() }

// Headers returns the first APDU octet of every confirmed request received.
func (r *Responder) Headers() []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]byte(nil), r.headers...)
}

// Close stops the responder. It is safe for concurrent and repeated calls:
// the first does the work and every call returns its result.
func (r *Responder) Close() error {
	r.closeOnce.Do(func() {
		r.closeErr = r.conn.Close()
		<-r.done
	})
	return r.closeErr
}

// npduEnd returns the offset of the APDU in an NPDU that starts at off, or
// -1 when the NPDU is truncated. Layout: version, control, then DNET (2),
// DLEN (1) and DADR when control bit 0x20 is set, SNET (2), SLEN (1) and SADR
// when bit 0x08 is set, and a hop count when DNET is present.
func npduEnd(pkt []byte, off int) int {
	if off+2 > len(pkt) {
		return -1
	}
	ctrl := pkt[off+1]
	off += 2
	hasDNET := ctrl&0x20 != 0
	if hasDNET {
		off += 2
		if off >= len(pkt) {
			return -1
		}
		off += 1 + int(pkt[off])
	}
	if ctrl&0x08 != 0 {
		off += 2
		if off >= len(pkt) {
			return -1
		}
		off += 1 + int(pkt[off])
	}
	if hasDNET {
		off++
	}
	return off
}

func (r *Responder) loop() {
	defer close(r.done)
	buf := make([]byte, 2048)
	for {
		n, src, err := r.conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		pkt := buf[:n]
		// BVLC: type 0x81, function 0x0a (Original-Unicast-NPDU), length.
		if n < 6 || pkt[0] != 0x81 || pkt[1] != 0x0a {
			continue
		}
		off := npduEnd(pkt, 4)
		// Confirmed-Request PDU, unsegmented: type/flags, max segs/APDU,
		// invoke ID, service choice.
		if off < 0 || off+4 > n || pkt[off]>>4 != 0 {
			continue
		}
		header, invokeID, service := pkt[off], pkt[off+2], pkt[off+3]
		r.requests.Add(1)
		r.mu.Lock()
		r.headers = append(r.headers, header)
		r.mu.Unlock()

		var a []byte
		switch r.mode {
		case ModeSilent:
			continue
		case ModeReject:
			a = []byte{0x60, invokeID, r.reason}
		case ModeError:
			a = []byte{0x50, invokeID, service, 0x91, r.errClass, 0x91, r.errCode}
		case ModeAbort:
			a = []byte{0x71, invokeID, r.reason} // server bit set
		case ModeMalformedACK:
			a = []byte{0x30, invokeID, service, 0x0C, 0x00}
		}
		npdu := append([]byte{0x01, 0x00}, a...)
		l := 4 + len(npdu)
		frame := append([]byte{0x81, 0x0a, byte(l >> 8), byte(l)}, npdu...)
		_, _ = r.conn.WriteToUDPAddrPort(frame, src)
	}
}
