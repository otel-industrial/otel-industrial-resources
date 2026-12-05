package bacnetreceiver

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/worldiety/bacnet/apdu"
	"github.com/worldiety/bacnet/common/netprim"
	"github.com/worldiety/bacnet/common/types"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/bacnetreceiver/internal/bacnettest"
)

func startResponder(t *testing.T, mode bacnettest.Mode, reason, class, code byte) *bacnettest.Responder {
	t.Helper()
	r, err := bacnettest.NewResponder(mode, reason, class, code)
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func addrOf(s string) netprim.Address {
	return netprim.NewAddressFromAddrPort(netip.MustParseAddrPort(s))
}

// runtimeFor starts a library runtime that takes replies from addr.
func runtimeFor(t *testing.T, timeout time.Duration, addr string) *libraryRuntime {
	t.Helper()
	rt, err := newLibraryRuntime(timeout, netip.MustParseAddrPort(addr))
	require.NoError(t, err)
	t.Cleanup(func() { _ = rt.Close() })
	return rt
}

// readFrom reads Present_Value from the peer at addr on a runtime of its own.
func readFrom(ctx context.Context, t *testing.T, addr string) error {
	t.Helper()
	return readPV(ctx, t, runtimeFor(t, 2*time.Second, addr).client(), addrOf(addr))
}

func TestResponderAnswersAreTyped(t *testing.T) {
	ctx := context.Background()

	t.Run("reject unrecognized service", func(t *testing.T) {
		r := startResponder(t, bacnettest.ModeReject, 9, 0, 0)
		var rej apdu.RemoteRejectAPDU
		require.ErrorAs(t, readFrom(ctx, t, r.Addr()), &rej)
		assert.Equal(t, apdu.RejectReasonUnrecognizedService, rej.RejectReason)
	})
	t.Run("error", func(t *testing.T) {
		r := startResponder(t, bacnettest.ModeError, 0, 2, 32)
		var e apdu.RemoteErrorAPDU
		require.ErrorAs(t, readFrom(ctx, t, r.Addr()), &e)
		assert.Equal(t, apdu.ErrorClassProperty, e.ErrorClass)
		assert.Equal(t, apdu.ErrorCodePropertyUnknownProperty, e.ErrorCode)
	})
	t.Run("abort segmentation not supported", func(t *testing.T) {
		r := startResponder(t, bacnettest.ModeAbort, 4, 0, 0)
		err := readFrom(ctx, t, r.Addr())
		assert.True(t, replyTooBig(err), "abort reason 4 must count as a reply too big: %v", err)
		assert.True(t, isDeviceAnswer(err))
	})
	t.Run("abort out of resources", func(t *testing.T) {
		r := startResponder(t, bacnettest.ModeAbort, 9, 0, 0)
		err := readFrom(ctx, t, r.Addr())
		assert.False(t, replyTooBig(err))
		assert.True(t, isDeviceAnswer(err))
	})
	t.Run("malformed ACK", func(t *testing.T) {
		r := startResponder(t, bacnettest.ModeMalformedACK, 0, 0, 0)
		assert.ErrorIs(t, readFrom(ctx, t, r.Addr()), apdu.ErrDecodeFailure)
	})
}

// TestRequestsDeclineSegmentedReplies checks the segmented-response-accepted
// bit (0x02 of the first APDU octet) is clear, so a device answers a reply
// that's too big with Abort reason 4 instead of a segmented reply.
func TestRequestsDeclineSegmentedReplies(t *testing.T) {
	r := startResponder(t, bacnettest.ModeError, 0, 2, 32)
	c := wireClient(t, r.Addr())
	_, _ = c.ReadObjects(context.Background(), []ObjectConfig{{Type: "analog-value", Instance: 1}})
	require.NotEmpty(t, r.Headers())
	for _, h := range r.Headers() {
		assert.Zero(t, h&0x02, "request header %#02x accepts segmented replies", h)
	}
}

func TestSilentDeviceIsDown(t *testing.T) {
	r := startResponder(t, bacnettest.ModeSilent, 0, 0, 0)
	cfg := createDefaultConfig().(*Config)
	cfg.Endpoint = r.Addr()
	cfg.RequestTimeout = 200 * time.Millisecond
	c := newWorldietyClient(cfg)
	require.NoError(t, c.Connect(context.Background()))
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	_, err := c.ReadObjects(context.Background(), []ObjectConfig{{Type: "analog-value", Instance: 1}})
	require.ErrorIs(t, err, apdu.ErrAPDUTimeout)
	require.Eventually(t, func() bool { return r.Requests() == 2 }, 5*time.Second, 10*time.Millisecond,
		"one ReadPropertyMultiple, one ReadProperty probe")
	require.Never(t, func() bool { return r.Requests() > 2 }, 300*time.Millisecond, 50*time.Millisecond,
		"no more requests after the probe")
}

// TestCancelFreesInvokeSlots cancels more requests than the library has
// invoke IDs (16 by default), then completes a read on the same runtime.
func TestCancelFreesInvokeSlots(t *testing.T) {
	silent := startResponder(t, bacnettest.ModeSilent, 0, 0, 0)
	d := startDevice(t, "127.0.0.1:0")
	// The device is the runtime's peer; the silent peer's address only
	// receives requests, so nothing from it needs to get through.
	rt := runtimeFor(t, 10*time.Second, d.Addr())

	// Built here, since require must not run off the test goroutine.
	id := testOID(t, types.ObjectTypeAnalogValue, 1)
	for i := 0; i < 40; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		errc := make(chan error, 1)
		go func() { errc <- readPVOf(ctx, rt.client(), addrOf(silent.Addr()), id) }()
		require.Eventually(t, func() bool { return silent.Requests() == int64(i+1) }, 2*time.Second, 5*time.Millisecond)
		cancel()
		select {
		case err := <-errc:
			require.ErrorIs(t, err, context.Canceled)
		case <-time.After(2 * time.Second):
			t.Fatal("cancelled request didn't return")
		}
	}
	require.NoError(t, readPV(context.Background(), t, rt.client(), addrOf(d.Addr())))
}
