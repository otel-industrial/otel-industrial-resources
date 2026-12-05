package bacnettest

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	bacnet "github.com/worldiety/bacnet"
	"github.com/worldiety/bacnet/apdu"
	baclog "github.com/worldiety/bacnet/common/log"
	"github.com/worldiety/bacnet/common/netprim"
	"github.com/worldiety/bacnet/common/types"
	"github.com/worldiety/bacnet/encoding"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	// Set before any runtime is built; the library reads it unsynchronized.
	baclog.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	goleak.VerifyTestMain(m)
}

func listenEphemeral(t *testing.T) *net.UDPConn {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	return c
}

func newClient(t *testing.T) apdu.Client {
	t.Helper()
	rt, err := bacnet.NewClientRuntimeWithConn(listenEphemeral(t), bacnet.DefaultClientRuntimeConfig())
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = rt.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; _ = rt.Close() })
	return rt.Client()
}

func oid(t *testing.T, typ types.ObjectType, inst uint32) types.ObjectIdentifier {
	t.Helper()
	id, err := types.NewObjectIdentifier(typ, inst)
	require.NoError(t, err)
	return id
}

func TestDeviceReadProperty(t *testing.T) {
	d, err := NewDevice("127.0.0.1:0", Fixture())
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close() })
	dst := netprim.NewAddressFromAddrPort(netip.MustParseAddrPort(d.Addr()))
	c := newClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ack, err := c.ReadProperty(ctx, dst, apdu.ReadPropertyRequest{ObjectIdentifier: oid(t, types.ObjectTypeAnalogInput, 1), PropertyIdentifier: types.PropertyIdentifierPresentValue})
	require.NoError(t, err)
	v, _, err := encoding.DecodeApplicationValue(ack.PropertyValue, 0)
	require.NoError(t, err)
	assert.Equal(t, encoding.AppReal(-7.5), v)

	_, err = c.ReadProperty(ctx, dst, apdu.ReadPropertyRequest{ObjectIdentifier: oid(t, types.ObjectTypeAnalogValue, 999), PropertyIdentifier: types.PropertyIdentifierPresentValue})
	var re apdu.RemoteErrorAPDU
	require.ErrorAs(t, err, &re)
	assert.Equal(t, apdu.ErrorClassObject, re.ErrorClass)
	assert.Equal(t, apdu.ErrorCodeObjectUnknownObject, re.ErrorCode)

	_, err = c.ReadProperty(ctx, dst, apdu.ReadPropertyRequest{ObjectIdentifier: oid(t, types.ObjectTypeBinaryValue, 1), PropertyIdentifier: types.PropertyIdentifierUnits})
	require.ErrorAs(t, err, &re)
	assert.Equal(t, apdu.ErrorClassProperty, re.ErrorClass)
	assert.Equal(t, apdu.ErrorCodePropertyUnknownProperty, re.ErrorCode)
}

func TestDeviceReadPropertyMultiple(t *testing.T) {
	d, err := NewDevice("127.0.0.1:0", Fixture())
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close() })
	dst := netprim.NewAddressFromAddrPort(netip.MustParseAddrPort(d.Addr()))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ack, err := newClient(t).ReadPropertyMultiple(ctx, dst, apdu.ReadPropertyMultipleRequest{Specs: []apdu.ReadAccessSpecification{
		{ObjectIdentifier: oid(t, types.ObjectTypeAnalogInput, 1), Properties: []apdu.PropertyReference{
			{PropertyIdentifier: types.PropertyIdentifierPresentValue},
			{PropertyIdentifier: types.PropertyIdentifierStatusFlags},
			{PropertyIdentifier: types.PropertyIdentifierUnits},
		}},
		{ObjectIdentifier: oid(t, types.ObjectTypeBinaryValue, 1), Properties: []apdu.PropertyReference{
			{PropertyIdentifier: types.PropertyIdentifierPresentValue},
			{PropertyIdentifier: types.PropertyIdentifierUnits},
		}},
	}})
	require.NoError(t, err)
	require.Len(t, ack.Results, 2)

	ai := ack.Results[0].Results
	require.Len(t, ai, 3)
	for i, want := range []encoding.ApplicationValue{
		encoding.AppReal(-7.5),
		encoding.AppBitString{Bits: []bool{false, false, false, true}},
		encoding.AppEnum(62),
	} {
		v, _, err := encoding.DecodeApplicationValue(ai[i].PropertyValue, 0)
		require.NoError(t, err)
		assert.Equal(t, want, v)
	}
	bv := ack.Results[1].Results
	require.Len(t, bv, 2)
	require.NotNil(t, bv[1].Error, "BV has no Units")
	class, code, err := bv[1].DecodeError()
	require.NoError(t, err)
	assert.Equal(t, apdu.ErrorClassProperty, class)
	assert.Equal(t, apdu.ErrorCodePropertyUnknownProperty, code)
}

// TestDeviceSurvivesStrayDatagrams sends the device datagrams that are not
// BACnet/IP, then checks it still answers. The library's receive loop ends on
// the first datagram it can't decode.
func TestDeviceSurvivesStrayDatagrams(t *testing.T) {
	d, err := NewDevice("127.0.0.1:0", Fixture())
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close() })
	stray, err := net.Dial("udp4", d.Addr())
	require.NoError(t, err)
	t.Cleanup(func() { _ = stray.Close() })
	for _, b := range [][]byte{[]byte("hello"), {0x81, 0x0a, 0x00, 0x09, 0x01}} {
		_, err := stray.Write(b)
		require.NoError(t, err)
	}

	dst := netprim.NewAddressFromAddrPort(netip.MustParseAddrPort(d.Addr()))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = newClient(t).ReadProperty(ctx, dst, apdu.ReadPropertyRequest{ObjectIdentifier: oid(t, types.ObjectTypeAnalogInput, 1), PropertyIdentifier: types.PropertyIdentifierPresentValue})
	require.NoError(t, err)
}

func TestDeviceCloseIsClean(t *testing.T) {
	d, err := NewDevice("127.0.0.1:0", Fixture())
	require.NoError(t, err)
	require.NoError(t, d.Close())
}

func TestDeviceCloseIsIdempotentAndConcurrent(t *testing.T) {
	d, err := NewDevice("127.0.0.1:0", Fixture())
	require.NoError(t, err)

	var finished, failed atomic.Int32
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if d.Close() != nil {
				failed.Add(1)
			}
			finished.Add(1)
		}()
	}
	// A later call, made once the concurrent ones have returned, must
	// return too.
	require.Eventually(t, func() bool { return finished.Load() == 2 }, 5*time.Second, 10*time.Millisecond)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if d.Close() != nil {
			failed.Add(1)
		}
		finished.Add(1)
	}()

	require.Eventually(t, func() bool { return finished.Load() == 3 }, 5*time.Second, 10*time.Millisecond)
	wg.Wait()
	assert.Zero(t, failed.Load())
}
