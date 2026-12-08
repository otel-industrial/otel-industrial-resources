// ulbios BACnet/IP interop peer.
//
// github.com/ulbios/bacnet is a codec library, not a server framework. It
// parses a handful of services (Who-Is, I-Am, ReadProperty, WriteProperty and
// the ACK/Error replies) and encodes a few primitives. This file supplies the
// UDP loop, the object table and the dispatch itself.
package main

import (
	"encoding/binary"
	"fmt"
	"log"
	"net"
	"os"

	"github.com/ulbios/bacnet"
	"github.com/ulbios/bacnet/objects"
	"github.com/ulbios/bacnet/plumbing"
	"github.com/ulbios/bacnet/services"
)

const (
	deviceInstance = 1234
	vendorID       = 999

	// Object types (ASHRAE 135 BACnetObjectType).
	otAnalogInput     uint16 = 0
	otAnalogValue     uint16 = 2
	otBinaryInput     uint16 = 3
	otBinaryValue     uint16 = 5
	otDevice          uint16 = 8
	otMultiStateInput uint16 = 13
	otMultiStateValue uint16 = 19

	// Property identifiers (all fit the single byte ulbios supports).
	propObjectIdentifier uint8 = 75
	propObjectType       uint8 = 79
	propPresentValue     uint8 = 85
	propStatusFlags      uint8 = 111
	propUnits            uint8 = 117

	// Error class/code pairs.
	errClassObject         uint8 = 1
	errClassProperty       uint8 = 2
	errCodeUnknownObject   uint8 = 31
	errCodeUnknownProperty uint8 = 32

	// Reject reason.
	rejectUnrecognizedService uint8 = 9
)

type objKey struct {
	typ  uint16
	inst uint32
}

// props maps property id to the application-tagged value payload.
type props map[uint8]objects.APDUPayload

func realVal(v float32) objects.APDUPayload { return objects.EncReal(v) }

func enum(v uint8) objects.APDUPayload { return objects.EncEnumerated(v) }

// uint1 encodes a one-byte unsigned integer. ulbios only ships a 2-byte
// unsigned encoder, so the generic Object type is used for minimal length.
func uint1(v uint8) objects.APDUPayload {
	o := objects.NewObject(objects.TagUnsignedInteger, false, []byte{v})
	o.Length = 1
	return o
}

var table = buildTable()

func buildTable() map[objKey]props {
	oid := func(t uint16, i uint32) objects.APDUPayload {
		return objects.EncObjectIdentifier(false, objects.TagBACnetObjectIdentifier, t, i)
	}
	// Status_Flags is a BACnetStatusFlags bit string (in-alarm, fault,
	// overridden, out-of-service). ulbios has no bit-string encoder, but the
	// generic Object type can carry one: one unused-bits byte (4) then the
	// flags byte, MSB first (in-alarm 0x80, fault 0x40, overridden 0x20,
	// out-of-service 0x10), so out-of-service alone = 0b0001_0000.
	statusOOS := objects.NewObject(objects.TagBitString, false, []byte{0x04, 0x10})
	statusOOS.Length = 2
	statusClear := objects.NewObject(objects.TagBitString, false, []byte{0x04, 0x00})
	statusClear.Length = 2

	mk := func(t uint16, i uint32, pv objects.APDUPayload, extra props) props {
		p := props{
			propObjectIdentifier: oid(t, i),
			propObjectType:       enum(uint8(t)),
			propPresentValue:     pv,
		}
		for k, v := range extra {
			p[k] = v
		}
		return p
	}
	return map[objKey]props{
		{otDevice, deviceInstance}: {
			propObjectIdentifier: oid(otDevice, deviceInstance),
			propObjectType:       enum(uint8(otDevice)),
		},
		{otAnalogInput, 1}:     mk(otAnalogInput, 1, realVal(-7.5), props{propUnits: enum(62), propStatusFlags: statusOOS}),
		{otAnalogValue, 1}:     mk(otAnalogValue, 1, realVal(42.25), props{propUnits: enum(98), propStatusFlags: statusClear}),
		{otBinaryInput, 1}:     mk(otBinaryInput, 1, enum(1), nil),
		{otBinaryValue, 1}:     mk(otBinaryValue, 1, enum(0), nil),
		{otMultiStateInput, 1}: mk(otMultiStateInput, 1, uint1(2), nil),
		{otMultiStateValue, 1}: mk(otMultiStateValue, 1, uint1(3), nil),
	}
}

func main() {
	mode := os.Getenv("UNSUPPORTED_SERVICE") // silent (default) | reject | error
	if mode == "" {
		mode = "silent"
	}
	addr := os.Getenv("BACNET_LISTEN")
	if addr == "" {
		addr = "0.0.0.0:47808"
	}
	conn, err := net.ListenPacket("udp", addr)
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	defer conn.Close()
	log.Printf("listening on %s, unsupported-service mode=%s", addr, mode)
	fmt.Println(`{"event":"ready","peer":"ulbios"}`)

	buf := make([]byte, 1500)
	for {
		n, remote, err := conn.ReadFrom(buf)
		if err != nil {
			log.Fatalf("read: %v", err)
		}
		pkt := append([]byte(nil), buf[:n]...)
		log.Printf("rx %d bytes from %s: %x", n, remote, pkt)
		reply := handle(pkt, mode)
		if reply == nil {
			log.Printf("no reply")
			continue
		}
		log.Printf("tx %d bytes to %s: %x", len(reply), remote, reply)
		if _, err := conn.WriteTo(reply, remote); err != nil {
			log.Printf("write: %v", err)
		}
	}
}

// handle returns the reply bytes, or nil for silence. It never panics: the
// ulbios parser indexes without bounds checks on short input.
func handle(pkt []byte, mode string) (reply []byte) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("recovered from parser panic: %v", r)
			reply = nil
		}
	}()
	if len(pkt) < 8 || pkt[0] != plumbing.BVLCType {
		return nil
	}
	msg, err := bacnet.Parse(pkt)
	if err != nil {
		log.Printf("bacnet.Parse: %v", err)
		return unsupported(pkt, mode)
	}
	switch m := msg.(type) {
	case *services.UnconfirmedWhoIs:
		// Ignores the optional device-instance range and answers every Who-Is.
		return iAm()
	case *services.ConfirmedReadProperty:
		return readProperty(m)
	default:
		log.Printf("parsed but unhandled %T", msg)
		return unsupported(pkt, mode)
	}
}

// iAm builds the I-Am by hand. bacnet.NewIAm ignores its deviceId argument and
// always encodes device instance 321 (services.IAmObjects hardcodes it).
func iAm() []byte {
	npdu := plumbing.NewNPDU(false, true, false, false)
	npdu.DNET = 0xFFFF
	npdu.DLEN = 0
	npdu.Hop = 0xFF
	u := services.NewUnconfirmedIAm(plumbing.NewBVLC(plumbing.BVLCFuncBroadcast), npdu)
	u.APDU.Objects = services.IAmObjects(deviceInstance, bacnet.DEFAULT_ACCEPTED_SIZE, bacnet.DEFAULT_SEGMENTATION_SUPPORT, vendorID)
	u.APDU.Objects[0] = objects.EncObjectIdentifier(false, objects.TagBACnetObjectIdentifier, otDevice, deviceInstance)
	u.SetLength()
	b, err := u.MarshalBinary()
	if err != nil {
		return nil
	}
	return b
}

func readProperty(m *services.ConfirmedReadProperty) []byte {
	if len(m.APDU.Objects) != 2 {
		return nil
	}
	// ulbios's DecObjectIdentifier shifts the type field by 20 instead of 22,
	// returning type*4, so decode the 32-bit identifier here.
	idObj, ok := m.APDU.Objects[0].(*objects.Object)
	if !ok || len(idObj.Data) != 4 {
		return nil
	}
	v := binary.BigEndian.Uint32(idObj.Data)
	key := objKey{uint16(v >> 22), v & 0x3FFFFF}
	propID, err := objects.DecPropertyIdentifier(m.APDU.Objects[1])
	if err != nil {
		return nil
	}
	invoke := m.APDU.InvokeID

	obj, ok := table[key]
	if !ok {
		return errorPDU(invoke, services.ServiceConfirmedReadProperty, errClassObject, errCodeUnknownObject)
	}
	val, ok := obj[propID]
	if !ok {
		return errorPDU(invoke, services.ServiceConfirmedReadProperty, errClassProperty, errCodeUnknownProperty)
	}

	c := services.NewComplexACK(plumbing.NewBVLC(plumbing.BVLCFuncUnicast), plumbing.NewNPDU(false, false, false, false))
	c.APDU.Service = services.ServiceConfirmedReadProperty
	c.APDU.InvokeID = invoke
	c.APDU.Objects = []objects.APDUPayload{
		objects.EncObjectIdentifier(true, 0, key.typ, key.inst),
		objects.EncPropertyIdentifier(true, 1, propID),
		objects.EncOpeningTag(3),
		val,
		objects.EncClosingTag(3),
	}
	c.SetLength()
	b, err := c.MarshalBinary()
	if err != nil {
		return nil
	}
	return b
}

func errorPDU(invoke, service, class, code uint8) []byte {
	e := services.NewError(plumbing.NewBVLC(plumbing.BVLCFuncUnicast), plumbing.NewNPDU(false, false, false, false))
	e.APDU.Service = service
	e.APDU.InvokeID = invoke
	e.APDU.Objects = services.ErrorObjects(class, code)
	e.SetLength()
	b, err := e.MarshalBinary()
	if err != nil {
		return nil
	}
	return b
}

// unsupported answers a request ulbios cannot parse. ulbios itself offers no
// answer here (its Parse returns ErrNotImplemented and its examples
// log.Fatalf), so the default is silence. UNSUPPORTED_SERVICE=reject|error
// lets the receiver's fallback be exercised against the other behaviours.
func unsupported(pkt []byte, mode string) []byte {
	if mode == "silent" {
		return nil
	}
	var npdu plumbing.NPDU
	if err := npdu.UnmarshalBinary(pkt[4:]); err != nil {
		return nil
	}
	off := 4 + npdu.MarshalLen()
	if len(pkt) < off+4 || pkt[off]>>4 != plumbing.ConfirmedReq {
		return nil
	}
	invoke, service := pkt[off+2], pkt[off+3]
	switch mode {
	case "reject":
		// ulbios has no Reject encoder: BVLC + NPDU + [0x60, invoke, reason].
		return []byte{0x81, 0x0a, 0x00, 0x09, 0x01, 0x00,
			plumbing.Reject << 4, invoke, rejectUnrecognizedService}
	case "error":
		// class=service(5), code=service-request-denied(29), the only
		// service-class code ulbios defines.
		return errorPDU(invoke, service, objects.ErrorClassService, objects.ErrorCodeServiceRequestDenied)
	}
	return nil
}
