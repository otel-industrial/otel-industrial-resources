package bacnetreceiver

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/worldiety/bacnet/apdu"
	"github.com/worldiety/bacnet/common/netprim"
	"github.com/worldiety/bacnet/common/types"
	"github.com/worldiety/bacnet/encoding"
)

// stubReader is an objectReader whose answers the test scripts. Calls happen
// under the client's lock, so the counters need no synchronization.
type stubReader struct {
	t        *testing.T
	rpm      func([]apdu.ReadAccessSpecification) (apdu.ReadPropertyMultipleACK, error)
	rp       func(apdu.ReadPropertyRequest) (apdu.ReadPropertyACK, error)
	rpmCalls int
	rpCalls  int
	stopped  bool
	closes   int
	closeErr error
	onClose  func() // runs inside Close when set
}

func (s *stubReader) ReadPropertyMultiple(_ context.Context, _ netprim.Address, req apdu.ReadPropertyMultipleRequest) (apdu.ReadPropertyMultipleACK, error) {
	s.rpmCalls++
	return s.rpm(req.Specs)
}

func (s *stubReader) ReadProperty(_ context.Context, _ netprim.Address, req apdu.ReadPropertyRequest) (apdu.ReadPropertyACK, error) {
	s.rpCalls++
	return s.rp(req)
}

func (s *stubReader) Stopped() bool { return s.stopped }
func (s *stubReader) Close() error {
	s.closes++
	if s.onClose != nil {
		s.onClose()
	}
	return s.closeErr
}

// healthy answers like a device whose every object has value 21.5, units
// percent and no flags set.
func healthyValue(t *testing.T, p types.PropertyIdentifier) []byte {
	switch p {
	case types.PropertyIdentifierPresentValue:
		return encoded(t, encoding.AppReal(21.5))
	case types.PropertyIdentifierStatusFlags:
		return encoded(t, encoding.AppBitString{Bits: []bool{false, false, false, false}})
	case types.PropertyIdentifierUnits:
		return encoded(t, encoding.AppEnum(98))
	}
	t.Fatalf("unexpected property %v", p)
	return nil
}

func healthyRPM(t *testing.T) func([]apdu.ReadAccessSpecification) (apdu.ReadPropertyMultipleACK, error) {
	return func(specs []apdu.ReadAccessSpecification) (apdu.ReadPropertyMultipleACK, error) {
		var ack apdu.ReadPropertyMultipleACK
		for _, s := range specs {
			r := apdu.ReadAccessResult{ObjectIdentifier: s.ObjectIdentifier}
			for _, p := range s.Properties {
				r.Results = append(r.Results, apdu.ReadPropertyResult{PropertyIdentifier: p.PropertyIdentifier, PropertyValue: healthyValue(t, p.PropertyIdentifier)})
			}
			ack.Results = append(ack.Results, r)
		}
		return ack, nil
	}
}

func healthyRP(t *testing.T) func(apdu.ReadPropertyRequest) (apdu.ReadPropertyACK, error) {
	return func(req apdu.ReadPropertyRequest) (apdu.ReadPropertyACK, error) {
		return apdu.ReadPropertyACK{ObjectIdentifier: req.ObjectIdentifier, PropertyIdentifier: req.PropertyIdentifier, PropertyValue: healthyValue(t, req.PropertyIdentifier)}, nil
	}
}

func failRPM(err error) func([]apdu.ReadAccessSpecification) (apdu.ReadPropertyMultipleACK, error) {
	return func([]apdu.ReadAccessSpecification) (apdu.ReadPropertyMultipleACK, error) {
		return apdu.ReadPropertyMultipleACK{}, err
	}
}

func failRP(err error) func(apdu.ReadPropertyRequest) (apdu.ReadPropertyACK, error) {
	return func(apdu.ReadPropertyRequest) (apdu.ReadPropertyACK, error) { return apdu.ReadPropertyACK{}, err }
}

// testDst is the device address the stub clients resolve to.
var testDst = netip.MustParseAddrPort("192.0.2.10:47808")

func newTestClient(t *testing.T, r *stubReader, rpmTimeoutLimit int) *worldietyClient {
	t.Helper()
	c := &worldietyClient{
		rpmTimeoutLimit: rpmTimeoutLimit,
		resolve:         func(context.Context) ([]netip.AddrPort, error) { return []netip.AddrPort{testDst}, nil },
		open:            func(netip.AddrPort) (objectReader, error) { return r, nil },
	}
	require.NoError(t, c.Connect(context.Background()))
	return c
}

var testObjects = []ObjectConfig{{Type: "analog-input", Instance: 1}, {Type: "binary-value", Instance: 1}}

// assertHealthy checks one poll's results against healthyValue.
func assertHealthy(t *testing.T, res []objectResult) {
	t.Helper()
	require.Len(t, res, 2)
	for _, r := range res {
		require.NoError(t, r.ValueErr)
		assert.InDelta(t, 21.5, r.Value, 1e-9)
		assert.True(t, r.HasFlags)
	}
	assert.Equal(t, "percent", res[0].Units)
	assert.Empty(t, res[1].Units, "Units is read only for analog objects")
}

func poll(t *testing.T, c *worldietyClient) []objectResult {
	t.Helper()
	res, err := c.ReadObjects(context.Background(), testObjects)
	require.NoError(t, err)
	return res
}

func TestReadObjectsRPM(t *testing.T) {
	r := &stubReader{t: t, rpm: healthyRPM(t), rp: func(apdu.ReadPropertyRequest) (apdu.ReadPropertyACK, error) {
		t.Fatal("unexpected ReadProperty")
		return apdu.ReadPropertyACK{}, nil
	}}
	assertHealthy(t, poll(t, newTestClient(t, r, 3)))
	assert.Equal(t, 1, r.rpmCalls)
}

func TestReadObjectsEmpty(t *testing.T) {
	r := &stubReader{t: t}
	res, err := newTestClient(t, r, 3).ReadObjects(context.Background(), nil)
	require.NoError(t, err)
	assert.Nil(t, res)
	assert.Zero(t, r.rpmCalls+r.rpCalls)
}

func TestReadObjectsUnrecognizedServiceSwitchesForGood(t *testing.T) {
	r := &stubReader{t: t, rpm: failRPM(apdu.RemoteRejectAPDU{RejectReason: apdu.RejectReasonUnrecognizedService}), rp: healthyRP(t)}
	c := newTestClient(t, r, 3)
	assertHealthy(t, poll(t, c))
	assertHealthy(t, poll(t, c))
	assert.Equal(t, 1, r.rpmCalls, "ReadPropertyMultiple must not be retried")
}

func TestReadObjectsDeviceAnswersFallBackForPollOnly(t *testing.T) {
	answers := []error{
		apdu.RemoteRejectAPDU{RejectReason: apdu.RejectReasonInvalidTag},
		apdu.RemoteErrorAPDU{ErrorClass: apdu.ErrorClassServices, ErrorCode: apdu.ErrorCodeOther},
		apdu.RemoteAbortAPDU{AbortReason: apdu.AbortReasonOutOfResources},
		errBatchLimit,
		fmt.Errorf("%w: truncated reply", apdu.ErrDecodeFailure),
		apdu.ErrUnexpectedPDU,
		fmt.Errorf("service choice: %w", apdu.ErrInvalidServiceChoice),
	}
	for _, a := range answers {
		t.Run(a.Error(), func(t *testing.T) {
			r := &stubReader{t: t, rpm: failRPM(a), rp: healthyRP(t)}
			c := newTestClient(t, r, 3)
			c.rpmTimeouts = 2
			assertHealthy(t, poll(t, c))
			assert.Zero(t, c.rpmTimeouts, "a device answer breaks the run of timeouts")
			assertHealthy(t, poll(t, c))
			assert.Equal(t, 2, r.rpmCalls, "ReadPropertyMultiple is tried again next poll")
		})
	}
}

func TestReadObjectsUndecodableRPMValueFallsBackForPollOnly(t *testing.T) {
	bad := func(specs []apdu.ReadAccessSpecification) (apdu.ReadPropertyMultipleACK, error) {
		ack, err := healthyRPM(t)(specs)
		ack.Results[0].Results[0].PropertyValue = []byte{0x44, 0x41} // REAL tag with 1 of 4 bytes
		return ack, err
	}
	r := &stubReader{t: t, rpm: bad, rp: healthyRP(t)}
	c := newTestClient(t, r, 3)
	assertHealthy(t, poll(t, c))
	assertHealthy(t, poll(t, c))
	assert.Equal(t, 2, r.rpmCalls)
}

func TestReadEachUndecodableValueIsThatPropertysError(t *testing.T) {
	rp := func(req apdu.ReadPropertyRequest) (apdu.ReadPropertyACK, error) {
		ack, err := healthyRP(t)(req)
		if req.PropertyIdentifier == types.PropertyIdentifierUnits {
			ack.PropertyValue = []byte{0x91} // ENUMERATED tag, no value
		}
		return ack, err
	}
	r := &stubReader{t: t, rpm: failRPM(apdu.RemoteRejectAPDU{RejectReason: apdu.RejectReasonUnrecognizedService}), rp: rp}
	res := poll(t, newTestClient(t, r, 3))
	require.NoError(t, res[0].ValueErr)
	assert.Empty(t, res[0].Units)
}

func TestReadObjectsTimeoutSwitchesAfterLimit(t *testing.T) {
	r := &stubReader{t: t, rpm: failRPM(apdu.ErrAPDUTimeout), rp: healthyRP(t)}
	c := newTestClient(t, r, 3)
	for i := 1; i <= 4; i++ {
		assertHealthy(t, poll(t, c))
	}
	assert.Equal(t, 3, r.rpmCalls)
}

func TestReadObjectsTimeoutCounterResetsOnSuccess(t *testing.T) {
	r := &stubReader{t: t, rp: healthyRP(t)}
	c := newTestClient(t, r, 2)
	r.rpm = failRPM(apdu.ErrAPDUTimeout)
	poll(t, c)
	r.rpm = healthyRPM(t)
	poll(t, c)
	r.rpm = failRPM(apdu.ErrAPDUTimeout)
	poll(t, c)
	poll(t, c)
	assert.Equal(t, 4, r.rpmCalls)
}

func TestReadObjectsTimeoutLimitZeroNeverSwitches(t *testing.T) {
	r := &stubReader{t: t, rpm: failRPM(apdu.ErrAPDUTimeout), rp: healthyRP(t)}
	c := newTestClient(t, r, 0)
	for i := 0; i < 5; i++ {
		assertHealthy(t, poll(t, c))
	}
	assert.Equal(t, 5, r.rpmCalls)
}

func TestReadObjectsDeadDevice(t *testing.T) {
	r := &stubReader{t: t, rpm: failRPM(apdu.ErrAPDUTimeout), rp: failRP(apdu.ErrAPDUTimeout)}
	c := newTestClient(t, r, 3)
	c.rpmTimeouts = 1
	_, err := c.ReadObjects(context.Background(), testObjects)
	require.ErrorIs(t, err, apdu.ErrAPDUTimeout)
	assert.Equal(t, 1, r.rpCalls, "one probe, then the poll ends")
	assert.Zero(t, c.rpmTimeouts, "a failed poll resets the count")
}

func TestReadObjectsCancelledProbeReportsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := &stubReader{t: t, rpm: failRPM(apdu.ErrAPDUTimeout), rp: failRP(fmt.Errorf("probe: %w", context.Canceled))}
	c := newTestClient(t, r, 3)
	_, err := c.ReadObjects(ctx, testObjects)
	require.ErrorIs(t, err, context.Canceled)
	assert.NotErrorIs(t, err, apdu.ErrAPDUTimeout, "a cancelled poll is not a dead device")
	assert.Equal(t, 1, r.rpCalls, "one probe, then the poll ends")
	assert.Zero(t, c.rpmTimeouts)
}

func TestReadObjectsProbeDeviceAnswerCountsAsAlive(t *testing.T) {
	probed := false
	rp := func(req apdu.ReadPropertyRequest) (apdu.ReadPropertyACK, error) {
		if !probed {
			probed = true
			return apdu.ReadPropertyACK{}, apdu.RemoteErrorAPDU{ErrorClass: apdu.ErrorClassProperty, ErrorCode: apdu.ErrorCodePropertyUnknownProperty}
		}
		return healthyRP(t)(req)
	}
	r := &stubReader{t: t, rpm: failRPM(apdu.ErrAPDUTimeout), rp: rp}
	c := newTestClient(t, r, 3)
	_, err := c.ReadObjects(context.Background(), testObjects)
	require.NoError(t, err)
	assert.Equal(t, 1, c.rpmTimeouts)
}

func TestReadObjectsFailedPollResetsFallback(t *testing.T) {
	r := &stubReader{t: t, rpm: failRPM(apdu.RemoteRejectAPDU{RejectReason: apdu.RejectReasonUnrecognizedService}), rp: healthyRP(t)}
	c := newTestClient(t, r, 3)
	poll(t, c)
	require.True(t, c.noRPM)
	r.rp = failRP(errors.New("socket closed"))
	_, err := c.ReadObjects(context.Background(), testObjects)
	require.Error(t, err)
	assert.False(t, c.noRPM, "the device may come back with different firmware")
}

func TestReadObjectsTransportAndContextErrorsEndThePoll(t *testing.T) {
	for _, e := range []error{errors.New("socket closed"), context.Canceled, context.DeadlineExceeded} {
		t.Run(e.Error(), func(t *testing.T) {
			r := &stubReader{t: t, rpm: failRPM(e), rp: healthyRP(t)}
			_, err := newTestClient(t, r, 3).ReadObjects(context.Background(), testObjects)
			require.ErrorIs(t, err, e)
			assert.Zero(t, r.rpCalls)
		})
	}
}

func TestReadObjectsPresentValueErrorSkipsOnlyThatObject(t *testing.T) {
	rp := func(req apdu.ReadPropertyRequest) (apdu.ReadPropertyACK, error) {
		if req.ObjectIdentifier == testOID(t, types.ObjectTypeAnalogInput, 1) && req.PropertyIdentifier == types.PropertyIdentifierPresentValue {
			return apdu.ReadPropertyACK{}, apdu.RemoteErrorAPDU{ErrorClass: apdu.ErrorClassObject, ErrorCode: apdu.ErrorCodeObjectUnknownObject}
		}
		return healthyRP(t)(req)
	}
	r := &stubReader{t: t, rpm: failRPM(apdu.RemoteRejectAPDU{RejectReason: apdu.RejectReasonUnrecognizedService}), rp: rp}
	res := poll(t, newTestClient(t, r, 3))
	assert.Error(t, res[0].ValueErr)
	assert.NoError(t, res[1].ValueErr)
}

func TestConnectResetsFallbackState(t *testing.T) {
	r := &stubReader{t: t}
	c := newTestClient(t, r, 3)
	c.noRPM, c.rpmTimeouts = true, 2
	require.NoError(t, c.Close(context.Background()))
	require.NoError(t, c.Connect(context.Background()))
	assert.False(t, c.noRPM)
	assert.Zero(t, c.rpmTimeouts)
}

// addressBook is a scripted resolver and opener for the client: resolve
// returns dst or err, and every open hands out the next reader.
type addressBook struct {
	dst     netip.AddrPort
	dsts    []netip.AddrPort
	err     error
	readers []*stubReader
	opened  []netip.AddrPort
	openErr error
}

// resolve answers with dsts when set, otherwise with dst alone.
func (b *addressBook) resolve(context.Context) ([]netip.AddrPort, error) {
	if b.err != nil {
		return nil, b.err
	}
	if b.dsts != nil {
		return b.dsts, nil
	}
	return []netip.AddrPort{b.dst}, nil
}

func newBookClient(t *testing.T, b *addressBook) *worldietyClient {
	t.Helper()
	c := &worldietyClient{
		rpmTimeoutLimit: 3,
		resolve:         b.resolve,
		open: func(dst netip.AddrPort) (objectReader, error) {
			if b.openErr != nil {
				return nil, b.openErr
			}
			b.opened = append(b.opened, dst)
			require.LessOrEqual(t, len(b.opened), len(b.readers), "more opens than scripted readers")
			return b.readers[len(b.opened)-1], nil
		},
	}
	require.NoError(t, c.Connect(context.Background()))
	return c
}

var otherDst = netip.MustParseAddrPort("192.0.2.20:47808")

func deadReader(t *testing.T) *stubReader {
	return &stubReader{t: t, rpm: failRPM(apdu.ErrAPDUTimeout), rp: failRP(apdu.ErrAPDUTimeout)}
}

func healthyReader(t *testing.T) *stubReader {
	return &stubReader{t: t, rpm: healthyRPM(t), rp: healthyRP(t)}
}

// A host name that resolves to a new address after a failed poll gets a new
// socket for that address, and the old one is closed.
func TestFailedPollFollowsNewAddress(t *testing.T) {
	old, next := deadReader(t), healthyReader(t)
	b := &addressBook{dst: testDst, readers: []*stubReader{old, next}}
	c := newBookClient(t, b)

	b.dst = otherDst
	_, err := c.ReadObjects(context.Background(), testObjects)
	require.ErrorIs(t, err, apdu.ErrAPDUTimeout)
	assert.Equal(t, []netip.AddrPort{testDst, otherDst}, b.opened)
	assert.Equal(t, 1, old.closes)
	assert.Equal(t, otherDst, c.dst)

	assertHealthy(t, poll(t, c))
	assert.Equal(t, 1, next.rpmCalls)
}

// A host name with several addresses may come back in another order. While
// the current address is still among them, a failed poll keeps the socket.
func TestFailedPollKeepsSocketWhenAnswerIsShuffled(t *testing.T) {
	r := deadReader(t)
	b := &addressBook{dsts: []netip.AddrPort{testDst, otherDst}, readers: []*stubReader{r}}
	c := newBookClient(t, b)
	require.Equal(t, testDst, c.dst)

	b.dsts = []netip.AddrPort{otherDst, testDst}
	_, err := c.ReadObjects(context.Background(), testObjects)
	require.ErrorIs(t, err, apdu.ErrAPDUTimeout)
	assert.Len(t, b.opened, 1, "a shuffled answer must not move the socket")
	assert.Zero(t, r.closes)
	assert.Equal(t, testDst, c.dst)
}

// A stopped runtime is replaced for the address it had while that address is
// still in the answer, whatever the order.
func TestStoppedRuntimeKeepsAddressInShuffledAnswer(t *testing.T) {
	old, next := healthyReader(t), healthyReader(t)
	b := &addressBook{dsts: []netip.AddrPort{testDst, otherDst}, readers: []*stubReader{old, next}}
	c := newBookClient(t, b)

	old.stopped = true
	b.dsts = []netip.AddrPort{otherDst, testDst}
	_, err := c.ReadObjects(context.Background(), testObjects)
	require.ErrorContains(t, err, "receive loop stopped")
	assert.Equal(t, []netip.AddrPort{testDst, testDst}, b.opened)
}

// While the address is unchanged, a failed poll keeps the socket.
func TestFailedPollKeepsSocketForSameAddress(t *testing.T) {
	r := deadReader(t)
	b := &addressBook{dst: testDst, readers: []*stubReader{r}}
	c := newBookClient(t, b)
	for i := 0; i < 3; i++ {
		_, err := c.ReadObjects(context.Background(), testObjects)
		require.ErrorIs(t, err, apdu.ErrAPDUTimeout)
	}
	assert.Len(t, b.opened, 1)
	assert.Zero(t, r.closes)
}

// A resolution failure after a failed poll is reported with the poll's
// error, and the current socket is kept.
func TestFailedPollResolveErrorKeepsSocket(t *testing.T) {
	r := deadReader(t)
	b := &addressBook{dst: testDst, readers: []*stubReader{r}}
	c := newBookClient(t, b)

	b.err = errors.New("no such host")
	_, err := c.ReadObjects(context.Background(), testObjects)
	require.ErrorIs(t, err, apdu.ErrAPDUTimeout)
	require.ErrorIs(t, err, b.err)
	assert.Len(t, b.opened, 1)
	assert.Zero(t, r.closes)

	b.err = nil
	r.rpm, r.rp = healthyRPM(t), healthyRP(t)
	assertHealthy(t, poll(t, c))
}

// A socket for the new address that can't be opened is reported, and the
// current socket is kept.
func TestFailedPollOpenErrorKeepsSocket(t *testing.T) {
	r := deadReader(t)
	b := &addressBook{dst: testDst, readers: []*stubReader{r}}
	c := newBookClient(t, b)

	b.dst, b.openErr = otherDst, errors.New("too many open files")
	_, err := c.ReadObjects(context.Background(), testObjects)
	require.ErrorIs(t, err, apdu.ErrAPDUTimeout)
	require.ErrorIs(t, err, b.openErr)
	assert.Equal(t, testDst, c.dst)
	assert.Zero(t, r.closes)
}

// A runtime whose receive loop has ended fails the poll without a request,
// is closed, and is replaced for the same address. The error it ended with
// is reported.
func TestStoppedRuntimeIsReplaced(t *testing.T) {
	old, next := healthyReader(t), healthyReader(t)
	b := &addressBook{dst: testDst, readers: []*stubReader{old, next}}
	c := newBookClient(t, b)
	c.noRPM = true

	old.stopped, old.closeErr = true, errors.New("read failure")
	_, err := c.ReadObjects(context.Background(), testObjects)
	require.ErrorContains(t, err, "receive loop stopped")
	require.ErrorIs(t, err, old.closeErr)
	assert.Zero(t, old.rpmCalls+old.rpCalls, "a stopped runtime gets no requests")
	assert.Equal(t, 1, old.closes)
	assert.Equal(t, []netip.AddrPort{testDst, testDst}, b.opened)
	assert.False(t, c.noRPM, "a failed poll resets the fallback")

	assertHealthy(t, poll(t, c))
	assert.Equal(t, 1, next.rpmCalls)
}

// A receive loop that ends during a poll is replaced on that same failed
// poll, not one poll later.
func TestRuntimeStoppingMidPollIsReplacedAtOnce(t *testing.T) {
	old, next := healthyReader(t), healthyReader(t)
	b := &addressBook{dst: testDst, readers: []*stubReader{old, next}}
	c := newBookClient(t, b)

	old.rpm = func([]apdu.ReadAccessSpecification) (apdu.ReadPropertyMultipleACK, error) {
		old.stopped = true
		return apdu.ReadPropertyMultipleACK{}, errors.New("write: use of closed network connection")
	}
	_, err := c.ReadObjects(context.Background(), testObjects)
	require.ErrorContains(t, err, "use of closed network connection")
	require.ErrorContains(t, err, "receive loop stopped")
	assert.Equal(t, []netip.AddrPort{testDst, testDst}, b.opened, "the stopped runtime is replaced on the failed poll")
	assert.Equal(t, 1, old.closes)

	assertHealthy(t, poll(t, c))
	assert.Equal(t, 1, next.rpmCalls)
}

// If the endpoint can't be resolved, a stopped runtime is still replaced,
// for the address it had.
func TestStoppedRuntimeResolveErrorKeepsAddress(t *testing.T) {
	old, next := healthyReader(t), healthyReader(t)
	b := &addressBook{dst: testDst, readers: []*stubReader{old, next}}
	c := newBookClient(t, b)

	old.stopped, b.err = true, errors.New("no such host")
	_, err := c.ReadObjects(context.Background(), testObjects)
	require.ErrorContains(t, err, "receive loop stopped")
	require.ErrorIs(t, err, b.err)
	assert.Equal(t, []netip.AddrPort{testDst, testDst}, b.opened)
	assertHealthy(t, poll(t, c))
}

// If no new socket can be opened, the stopped runtime is kept and the next
// poll tries again.
func TestStoppedRuntimeOpenErrorTriesAgain(t *testing.T) {
	old, next := healthyReader(t), healthyReader(t)
	b := &addressBook{dst: testDst, readers: []*stubReader{old, next}}
	c := newBookClient(t, b)

	old.stopped, b.openErr = true, errors.New("too many open files")
	_, err := c.ReadObjects(context.Background(), testObjects)
	require.ErrorIs(t, err, b.openErr)
	assert.Zero(t, old.closes)

	b.openErr = nil
	_, err = c.ReadObjects(context.Background(), testObjects)
	require.ErrorContains(t, err, "receive loop stopped")
	assert.Equal(t, 1, old.closes)
	assertHealthy(t, poll(t, c))
}

func TestConnectErrors(t *testing.T) {
	b := &addressBook{dst: testDst, err: errors.New("no such host")}
	c := &worldietyClient{
		resolve: b.resolve,
		open:    func(netip.AddrPort) (objectReader, error) { return nil, b.openErr },
	}
	require.ErrorIs(t, c.Connect(context.Background()), b.err)
	b.err, b.openErr = nil, errors.New("too many open files")
	require.ErrorIs(t, c.Connect(context.Background()), b.openErr)
	assert.Nil(t, c.r)
}

func TestConnectTwiceOpensOnce(t *testing.T) {
	b := &addressBook{dst: testDst, readers: []*stubReader{healthyReader(t)}}
	c := newBookClient(t, b)
	require.NoError(t, c.Connect(context.Background()))
	assert.Len(t, b.opened, 1)
}

// Close returns when its ctx ends, even while a poll holds the client. The
// socket is still closed once that poll ends.
func TestCloseHonorsContext(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	r := healthyReader(t)
	r.rpm = func([]apdu.ReadAccessSpecification) (apdu.ReadPropertyMultipleACK, error) {
		close(entered)
		<-release
		return apdu.ReadPropertyMultipleACK{}, apdu.ErrAPDUTimeout
	}
	r.rp = failRP(apdu.ErrAPDUTimeout)
	c := newBookClient(t, &addressBook{dst: testDst, readers: []*stubReader{r}})

	polled := make(chan struct{})
	go func() {
		defer close(polled)
		_, _ = c.ReadObjects(context.Background(), testObjects)
	}()
	<-entered
	released := false
	t.Cleanup(func() {
		if !released {
			close(release)
		}
		<-polled
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	closed := make(chan error, 1)
	go func() { closed <- c.Close(ctx) }()
	var closeErr error
	require.Eventually(t, func() bool {
		select {
		case closeErr = <-closed:
			return true
		default:
			return false
		}
	}, 5*time.Second, 10*time.Millisecond, "Close must return when its ctx ends")
	require.ErrorIs(t, closeErr, context.Canceled)

	released = true
	close(release)
	<-polled
	require.Eventually(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return r.closes == 1 && c.r == nil
	}, 5*time.Second, 10*time.Millisecond, "the socket is closed once the poll ends")
}

// isClosed reports, without blocking, whether ch is closed.
func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// captureSpawn makes c hand Close's background work to the returned channel
// instead of starting it, so a test runs it at a chosen moment.
func captureSpawn(c *worldietyClient) <-chan func() {
	ch := make(chan func(), 1)
	c.spawn = func(f func()) { ch <- f }
	return ch
}

// A Close whose ctx ended closes only the runtime that was live when Close
// was called. Here a Connect runs between that Close and its background
// close. The background close must leave what Connect left in place.
func TestLateCloseSparesLaterConnect(t *testing.T) {
	r := healthyReader(t)
	c := newBookClient(t, &addressBook{dst: testDst, readers: []*stubReader{r, healthyReader(t)}})
	work := captureSpawn(c)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.ErrorIs(t, c.Close(ctx), context.Canceled)
	late := <-work

	require.NoError(t, c.Connect(context.Background()))
	late()

	assert.Same(t, r, c.r, "the client keeps the reader Connect left in place")
	assert.Zero(t, r.closes, "the late close tore it down")
}

// An ordinary Close, whose ctx never ends, still closes even when a Connect
// takes the client's lock before Close's background work does. Only a Close
// that has already given up yields to a later Connect.
func TestCloseStillClosesWhenConnectRunsFirst(t *testing.T) {
	r := healthyReader(t)
	c := newBookClient(t, &addressBook{dst: testDst, readers: []*stubReader{r}})
	work := captureSpawn(c)

	closed := make(chan error, 1)
	go func() { closed <- c.Close(context.Background()) }()
	pending := <-work
	require.NoError(t, c.Connect(context.Background()))
	pending()

	var closeErr error
	require.Eventually(t, func() bool {
		select {
		case closeErr = <-closed:
			return true
		default:
			return false
		}
	}, 5*time.Second, 10*time.Millisecond, "Close must return")
	require.NoError(t, closeErr)
	assert.Equal(t, 1, r.closes)
	assert.Nil(t, c.r)
}

// If Close's ctx ends while its background work is already closing for it
// (a Connect ran in between), Close reports that close, not the ctx.
func TestCloseCommittedBeforeCtxEndsReportsTheClose(t *testing.T) {
	inClose, finish := make(chan struct{}), make(chan struct{})
	r := healthyReader(t)
	r.onClose = func() {
		close(inClose)
		<-finish
	}
	c := newBookClient(t, &addressBook{dst: testDst, readers: []*stubReader{r}})
	work := captureSpawn(c)

	ctx, cancel := context.WithCancel(context.Background())
	closed := make(chan error, 1)
	go func() { closed <- c.Close(ctx) }()
	pending := <-work
	require.NoError(t, c.Connect(context.Background()))
	ran := make(chan struct{})
	go func() { defer close(ran); pending() }()
	require.Eventually(t, func() bool { return isClosed(inClose) }, 5*time.Second, 10*time.Millisecond,
		"the background work never started closing")
	cancel()
	require.Never(t, func() bool { return len(closed) > 0 }, 100*time.Millisecond, 10*time.Millisecond,
		"Close must wait for the close it committed to")
	close(finish)
	require.Eventually(t, func() bool { return isClosed(ran) }, 5*time.Second, 10*time.Millisecond)

	var closeErr error
	require.Eventually(t, func() bool {
		select {
		case closeErr = <-closed:
			return true
		default:
			return false
		}
	}, 5*time.Second, 10*time.Millisecond)
	require.NoError(t, closeErr, "the close happened, so Close reports its result")
	assert.Equal(t, 1, r.closes)
}

func TestReadObjectsNotConnected(t *testing.T) {
	c := newWorldietyClient(createDefaultConfig().(*Config))
	_, err := c.ReadObjects(context.Background(), testObjects)
	require.ErrorContains(t, err, "not connected")
}

func TestResolveIPv4(t *testing.T) {
	got, err := resolveIPv4(context.Background(), "192.0.2.1:47808")
	require.NoError(t, err)
	assert.Equal(t, []netip.AddrPort{netip.MustParseAddrPort("192.0.2.1:47808")}, got)

	got, err = resolveIPv4(context.Background(), "[::ffff:192.0.2.1]:47809")
	require.NoError(t, err)
	assert.Equal(t, []netip.AddrPort{netip.MustParseAddrPort("192.0.2.1:47809")}, got, "a 4-in-6 address is unmapped")

	got, err = resolveIPv4(context.Background(), "localhost:47808")
	require.NoError(t, err)
	require.NotEmpty(t, got)
	for _, a := range got {
		assert.True(t, a.Addr().Is4())
		assert.Equal(t, uint16(47808), a.Port())
	}

	for _, bad := range []string{"no-port", "192.0.2.1:http"} {
		_, err := resolveIPv4(context.Background(), bad)
		assert.Error(t, err, bad)
	}

	// A cancelled lookup fails without waiting on the network.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = resolveIPv4(ctx, "bacnet-device.invalid:47808")
	assert.ErrorContains(t, err, "resolving bacnet-device.invalid:47808")
}

func TestIsDeviceAnswer(t *testing.T) {
	assert.True(t, isDeviceAnswer(apdu.RemoteErrorAPDU{}))
	assert.True(t, isDeviceAnswer(fmt.Errorf("x: %w", apdu.RemoteRejectAPDU{})))
	assert.True(t, isDeviceAnswer(apdu.RemoteAbortAPDU{}))
	assert.False(t, isDeviceAnswer(apdu.ErrAPDUTimeout))
	assert.False(t, isDeviceAnswer(errors.New("socket closed")))
}
