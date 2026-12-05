// Package bacnettest provides BACnet/IP peers for the receiver's tests and
// simulator.
package bacnettest

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"sync"

	bacnet "github.com/worldiety/bacnet"
	"github.com/worldiety/bacnet/apdu"
	"github.com/worldiety/bacnet/common/types"
	"github.com/worldiety/bacnet/encoding"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/bacnetreceiver/internal/bvlcconn"
)

// DeviceInstance is the device instance every test peer uses.
const DeviceInstance uint32 = 1234

// objectTypeMultiStateValue is the standard object type the library has no
// constant for.
const objectTypeMultiStateValue types.ObjectType = 19

// Engineering-unit codes the library has no constants for.
const (
	unitsDegreesCelsius = 62
	unitsPercent        = 98
)

// Object is one BACnet object and the property values it serves.
type Object struct {
	Type       types.ObjectType
	Instance   uint32
	Properties map[types.PropertyIdentifier]encoding.ApplicationValue
}

func flags(outOfService bool) encoding.AppBitString {
	return encoding.AppBitString{Bits: []bool{false, false, false, outOfService}}
}

// Fixture is the object set every interop peer serves.
func Fixture() []Object {
	pv := types.PropertyIdentifierPresentValue
	sf := types.PropertyIdentifierStatusFlags
	un := types.PropertyIdentifierUnits
	return []Object{
		{types.ObjectTypeAnalogInput, 1, map[types.PropertyIdentifier]encoding.ApplicationValue{pv: encoding.AppReal(-7.5), sf: flags(true), un: encoding.AppEnum(unitsDegreesCelsius)}},
		{types.ObjectTypeAnalogValue, 1, map[types.PropertyIdentifier]encoding.ApplicationValue{pv: encoding.AppReal(42.25), sf: flags(false), un: encoding.AppEnum(unitsPercent)}},
		{types.ObjectTypeBinaryInput, 1, map[types.PropertyIdentifier]encoding.ApplicationValue{pv: encoding.AppEnum(1), sf: flags(false)}},
		{types.ObjectTypeBinaryValue, 1, map[types.PropertyIdentifier]encoding.ApplicationValue{pv: encoding.AppEnum(0), sf: flags(false)}},
		{types.ObjectTypeMultiStateInput, 1, map[types.PropertyIdentifier]encoding.ApplicationValue{pv: encoding.AppUnsignedInteger(2), sf: flags(false)}},
		{objectTypeMultiStateValue, 1, map[types.PropertyIdentifier]encoding.ApplicationValue{pv: encoding.AppUnsignedInteger(3), sf: flags(false)}},
	}
}

// Device is a BACnet/IP device that answers ReadProperty and
// ReadPropertyMultiple from a fixed object table. The table is copied at
// construction and never changes, so handlers read it without locking.
type Device struct {
	conn    *net.UDPConn
	rt      *bacnet.ClientRuntime
	objects map[types.ObjectIdentifier]map[types.PropertyIdentifier]encoding.ApplicationValue
	cancel  context.CancelFunc
	done    chan error

	closeOnce sync.Once
	closeErr  error
}

// NewDevice listens on addr (host:port; port 0 picks one) and serves objects.
// The library's global logger must already be set.
func NewDevice(addr string, objects []Object) (*Device, error) {
	ua, err := net.ResolveUDPAddr("udp4", addr)
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp4", ua)
	if err != nil {
		return nil, err
	}
	// A device takes requests from any sender, so only datagrams the
	// library can't decode are dropped.
	rt, err := bacnet.NewClientRuntimeWithConn(bvlcconn.New(conn, nil), bacnet.DefaultClientRuntimeConfig())
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	d := &Device{conn: conn, rt: rt, objects: map[types.ObjectIdentifier]map[types.PropertyIdentifier]encoding.ApplicationValue{}, done: make(chan error, 1)}
	for _, o := range objects {
		id, err := types.NewObjectIdentifier(o.Type, o.Instance)
		if err != nil {
			_ = rt.Close()
			_ = conn.Close()
			return nil, err
		}
		props := make(map[types.PropertyIdentifier]encoding.ApplicationValue, len(o.Properties))
		for k, v := range o.Properties {
			props[k] = v
		}
		d.objects[id] = props
	}
	if err := rt.ASE().RegisterConfirmed(apdu.ServiceChoiceReadProperty, d.readProperty); err != nil {
		_ = rt.Close()
		_ = conn.Close()
		return nil, err
	}
	if err := rt.ASE().RegisterConfirmed(apdu.ServiceChoiceReadPropertyMultiple, d.readPropertyMultiple); err != nil {
		_ = rt.Close()
		_ = conn.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	go func() { d.done <- rt.Run(ctx) }()
	return d, nil
}

// Addr is the address the device listens on.
func (d *Device) Addr() string { return d.conn.LocalAddr().String() }

// SendRaw writes b as one datagram to addr from the device's own socket, so a
// test can send bytes that come from the device's address.
func (d *Device) SendRaw(addr string, b []byte) error {
	ua, err := net.ResolveUDPAddr("udp4", addr)
	if err != nil {
		return err
	}
	_, err = d.conn.WriteToUDP(b, ua)
	return err
}

// Close stops the device and releases its socket. It is safe to call more
// than once and from several goroutines. Every call returns the result of the
// first.
func (d *Device) Close() error {
	d.closeOnce.Do(func() {
		d.cancel()
		runErr := <-d.done
		if errors.Is(runErr, context.Canceled) {
			runErr = nil
		}
		// The runtime closes the socket itself, so a closed-socket error is
		// the normal result of a clean shutdown.
		d.closeErr = errors.Join(ignoreClosed(runErr), ignoreClosed(d.rt.Close()), ignoreClosed(d.conn.Close()))
	})
	return d.closeErr
}

// ignoreClosed maps a closed-socket error to nil and passes others through.
func ignoreClosed(err error) error {
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

// lookup returns the value, or the BACnet error class and code to answer.
func (d *Device) lookup(id types.ObjectIdentifier, p types.PropertyIdentifier) (encoding.ApplicationValue, apdu.ErrorClass, apdu.ErrorCode) {
	props, ok := d.objects[id]
	if !ok {
		return nil, apdu.ErrorClassObject, apdu.ErrorCodeObjectUnknownObject
	}
	v, ok := props[p]
	if !ok {
		return nil, apdu.ErrorClassProperty, apdu.ErrorCodePropertyUnknownProperty
	}
	return v, 0, 0
}

func (d *Device) readProperty(_ context.Context, ind apdu.ConfirmedIndicationICI) (apdu.ConfirmedResponseICI, error) {
	resp := apdu.ConfirmedResponseICI{Destination: ind.Source, InvokeID: ind.InvokeID}
	p := ind.ServiceRequest.Payload
	_, rawID, off, err := encoding.DecodeExpectedContextPrimitive(p, 0, 0)
	if err != nil {
		return resp, err
	}
	_, rawProp, _, err := encoding.DecodeExpectedContextPrimitive(p, off, 1)
	if err != nil {
		return resp, err
	}
	prop, err := encoding.DecodeUnsigned(rawProp)
	if err != nil {
		return resp, err
	}
	id := types.ObjectIdentifier(binary.BigEndian.Uint32(rawID))
	v, class, code := d.lookup(id, types.PropertyIdentifier(prop))
	if v == nil {
		resp.ResponseType = apdu.ConfirmedResponseTypeError
		resp.ServiceResponse.Payload = errorPayload(class, code)
		return resp, nil
	}
	val, err := encoding.EncodeApplicationValue(v)
	if err != nil {
		return resp, err
	}
	var out []byte
	out = append(out, encoding.EncodeContextPrimitive(0, rawID)...)
	out = append(out, encoding.EncodeContextPrimitive(1, rawProp)...)
	out = append(out, encoding.EncodeOpeningTag(3)...)
	out = append(out, val...)
	out = append(out, encoding.EncodeClosingTag(3)...)
	resp.ServiceResponse.Payload = out
	return resp, nil
}

func (d *Device) readPropertyMultiple(_ context.Context, ind apdu.ConfirmedIndicationICI) (apdu.ConfirmedResponseICI, error) {
	resp := apdu.ConfirmedResponseICI{Destination: ind.Source, InvokeID: ind.InvokeID}
	p := ind.ServiceRequest.Payload
	var out []byte
	for off := 0; off < len(p); {
		_, rawID, next, err := encoding.DecodeExpectedContextPrimitive(p, off, 0)
		if err != nil {
			return resp, err
		}
		if off, err = encoding.ExpectOpeningTag(p, next, 1); err != nil {
			return resp, err
		}
		id := types.ObjectIdentifier(binary.BigEndian.Uint32(rawID))
		out = append(out, encoding.EncodeContextPrimitive(0, rawID)...)
		out = append(out, encoding.EncodeOpeningTag(1)...)
		for {
			if closed, err := encoding.ExpectClosingTag(p, off, 1); err == nil {
				off = closed
				break
			}
			_, rawProp, next, err := encoding.DecodeExpectedContextPrimitive(p, off, 0)
			if err != nil {
				return resp, err
			}
			off = next
			if off < len(p) && encoding.LooksLikeContextPrimitiveTag(p[off], 1) {
				if _, _, next, err = encoding.DecodeExpectedContextPrimitive(p, off, 1); err != nil {
					return resp, err
				}
				off = next
			}
			prop, err := encoding.DecodeUnsigned(rawProp)
			if err != nil {
				return resp, err
			}
			out = append(out, encoding.EncodeContextPrimitive(2, rawProp)...)
			v, class, code := d.lookup(id, types.PropertyIdentifier(prop))
			if v == nil {
				out = append(out, encoding.EncodeOpeningTag(5)...)
				out = append(out, errorPayload(class, code)...)
				out = append(out, encoding.EncodeClosingTag(5)...)
				continue
			}
			val, err := encoding.EncodeApplicationValue(v)
			if err != nil {
				return resp, err
			}
			out = append(out, encoding.EncodeOpeningTag(4)...)
			out = append(out, val...)
			out = append(out, encoding.EncodeClosingTag(4)...)
		}
		out = append(out, encoding.EncodeClosingTag(1)...)
	}
	resp.ServiceResponse.Payload = out
	return resp, nil
}

// errorPayload encodes error-class and error-code as two ENUMERATED values.
func errorPayload(class apdu.ErrorClass, code apdu.ErrorCode) []byte {
	const enumerated = 9
	out := encoding.EncodeApplicationPrimitive(enumerated, encoding.EncodeUnsigned(uint32(class)))
	return append(out, encoding.EncodeApplicationPrimitive(enumerated, encoding.EncodeUnsigned(uint32(code)))...)
}
