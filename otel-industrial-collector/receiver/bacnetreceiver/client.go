package bacnetreceiver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/worldiety/bacnet/apdu"
	"github.com/worldiety/bacnet/common/netprim"
	"github.com/worldiety/bacnet/common/types"
	"github.com/worldiety/bacnet/encoding"
)

// objectResult is what one poll read for one object. ValueErr is set when
// Present_Value couldn't be read; the object is then skipped. Units is empty
// and HasFlags false when the device didn't return them.
type objectResult struct {
	Value    float64
	ValueErr error
	Units    string
	Flags    statusFlags
	HasFlags bool
}

// bacnetClient is the narrow interface the scraper uses. Keeping it separate
// from the BACnet library lets the scraper be tested without a device and
// keeps the library replaceable.
type bacnetClient interface {
	Connect(ctx context.Context) error
	Close(ctx context.Context) error
	ReadObjects(ctx context.Context, objs []ObjectConfig) ([]objectResult, error)
}

// objectReader is the part of the library's client that worldietyClient
// uses, plus Stopped and Close for the runtime behind it.
type objectReader interface {
	ReadProperty(ctx context.Context, dst netprim.Address, req apdu.ReadPropertyRequest) (apdu.ReadPropertyACK, error)
	ReadPropertyMultiple(ctx context.Context, dst netprim.Address, req apdu.ReadPropertyMultipleRequest) (apdu.ReadPropertyMultipleACK, error)
	// Stopped reports whether the runtime's receive loop has ended, so no
	// reply can arrive any more.
	Stopped() bool
	Close() error
}

// runtimeReader is the objectReader for a real device.
type runtimeReader struct {
	apdu.Client
	rt *libraryRuntime
}

func (r runtimeReader) Stopped() bool { return r.rt.stopped() }
func (r runtimeReader) Close() error  { return r.rt.Close() }

// worldietyClient adapts the worldiety BACnet library to bacnetClient.
type worldietyClient struct {
	resolve func(ctx context.Context) ([]netip.AddrPort, error) // every IPv4 address, at least one
	// spawn runs Close's background work. nil means a new goroutine; tests
	// set it to run that work at a chosen moment.
	spawn func(func())
	open  func(dst netip.AddrPort) (objectReader, error)

	// mu is held across network I/O on purpose. It serializes polls to the
	// one device. Close waits for a running poll, which ends within
	// request_timeout per request, unless Close's ctx ends first. A failed
	// poll also resolves DNS under mu (see reopen), so when the scrape ctx
	// has no deadline, a Close whose ctx has none either can wait out the
	// resolver's own timeouts.
	mu sync.Mutex
	r  objectReader
	// gen counts Connect calls. Connect bumps it while holding mu; Close
	// reads it without mu, to tell whether a Connect came after it.
	gen   atomic.Uint64
	dst   netip.AddrPort // the address r was opened for
	noRPM bool           // use ReadProperty only; reset on reconnect or a failed poll

	rpmTimeoutLimit int // consecutive RPM timeouts before noRPM; 0 never switches
	rpmTimeouts     int // consecutive polls so far; reset by an RPM success, a device answer, reconnect or a failed poll
}

func newWorldietyClient(cfg *Config) *worldietyClient {
	return &worldietyClient{
		rpmTimeoutLimit: cfg.RPMTimeoutsBeforeFallback,
		resolve:         func(ctx context.Context) ([]netip.AddrPort, error) { return resolveIPv4(ctx, cfg.address()) },
		open: func(dst netip.AddrPort) (objectReader, error) {
			rt, err := newLibraryRuntime(cfg.RequestTimeout, dst)
			if err != nil {
				return nil, err
			}
			return runtimeReader{Client: rt.client(), rt: rt}, nil
		},
	}
}

// resolveIPv4 resolves a host:port endpoint to all of its IPv4 addresses, in
// the order the resolver returned them. It returns at least one address when
// err is nil.
func resolveIPv4(ctx context.Context, address string) ([]netip.AddrPort, error) {
	host, portStr, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	port, err := strconv.ParseUint(portStr, 10, 16)
	if err != nil {
		return nil, fmt.Errorf("endpoint %s: port: %w", address, err)
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.AddrPort{netip.AddrPortFrom(ip.Unmap(), uint16(port))}, nil
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	if err != nil {
		return nil, fmt.Errorf("resolving %s: %w", address, err)
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("resolving %s: no IPv4 address", address)
	}
	// A 4-in-6 form is unmapped, since the device is IPv4.
	out := make([]netip.AddrPort, len(ips))
	for i, ip := range ips {
		out[i] = netip.AddrPortFrom(ip.Unmap(), uint16(port))
	}
	return out, nil
}

// addr is the device address in the library's form.
func (c *worldietyClient) addr() netprim.Address { return netprim.NewAddressFromAddrPort(c.dst) }

// Connect opens the UDP socket. BACnet/IP is connectionless, so this never
// contacts the device; a dead device shows up as a timeout on the first read.
func (c *worldietyClient) Connect(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen.Add(1)
	if c.r != nil {
		return nil
	}
	dsts, err := c.resolve(ctx)
	if err != nil {
		return err
	}
	dst := dsts[0]
	r, err := c.open(dst)
	if err != nil {
		return err
	}
	c.r, c.dst, c.noRPM, c.rpmTimeouts = r, dst, false, 0
	return nil
}

// Close closes the socket. It waits for a running poll to end, but returns
// ctx's error once ctx ends. The socket is then still closed in the
// background as soon as the poll ends, which takes at most a few
// request_timeouts. Whether the background close goes ahead is decided when
// it gets the lock. It skips the close, leaving the client as Connect left
// it, only if by then Close has given up and a Connect has taken the lock
// since Close was called. That Connect may have taken the lock while Close
// was still waiting. Otherwise it closes, so a Close that is still waiting
// always closes.
func (c *worldietyClient) Close(ctx context.Context) error {
	// state settles, once, whether this Close gave up before its background
	// work reached a decision, so the two never act on different answers.
	const (
		pending   int32 = iota
		gaveUp          // Close returned on ctx; a later Connect wins
		committed       // the background work closes for a waiting Close
	)
	var state atomic.Int32
	gen := c.gen.Load()
	done := make(chan error, 1)
	c.goSpawn(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.r == nil {
			done <- nil
			return
		}
		if c.gen.Load() != gen && !state.CompareAndSwap(pending, committed) {
			// Close gave up and a Connect has run since, so the runtime
			// now belongs to that Connect.
			done <- nil
			return
		}
		err := c.r.Close()
		c.r = nil
		done <- err
	})
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		if state.CompareAndSwap(pending, gaveUp) {
			return fmt.Errorf("closing the BACnet socket: %w", ctx.Err())
		}
		// The background work already holds the lock and is closing for
		// this call, so it finishes at once.
		return <-done
	}
}

// goSpawn runs f through spawn, or on a new goroutine when spawn is nil.
func (c *worldietyClient) goSpawn(f func()) {
	if c.spawn != nil {
		c.spawn(f)
		return
	}
	go f()
}

// ReadObjects reads objs in one poll. A failed poll means the device is down;
// the socket stays open, so the failure itself resets the ReadProperty
// fallback and the RPM timeout count, as a reconnect would. The device may
// come back with different firmware.
//
// A failed poll also resolves the endpoint again. If the address has changed,
// a new socket for the new address replaces the old one. If the runtime's
// receive loop has ended, before the poll or during it, the poll fails and a
// new socket replaces the old one, so the next poll can read the device
// again. A loop that had already ended fails the poll without contacting the
// device.
func (c *worldietyClient) ReadObjects(ctx context.Context, objs []ObjectConfig) ([]objectResult, error) {
	if len(objs) == 0 {
		return nil, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.r == nil {
		return nil, errors.New("not connected")
	}
	stopped := c.r.Stopped()
	var res []objectResult
	var err error
	if stopped {
		err = errors.New("BACnet receive loop stopped")
	} else {
		res, err = c.readObjects(ctx, objs)
	}
	if err == nil {
		return res, nil
	}
	c.noRPM, c.rpmTimeouts = false, 0
	if !stopped && c.r.Stopped() {
		// The loop ended during the poll; replace it now, not next poll.
		stopped = true
		err = errors.Join(err, errors.New("BACnet receive loop stopped"))
	}
	if rerr := c.reopen(ctx, stopped); rerr != nil {
		err = errors.Join(err, rerr)
	}
	return nil, err
}

// reopen runs after a failed poll. It resolves the endpoint again and opens a
// new socket and runtime when the current address is no longer among the
// resolved ones, or when force is set because the old runtime can no longer
// receive. If the endpoint can't be resolved, the current address is kept. The old runtime is closed only once
// the new one is open, so a failed open keeps it, and the next failed poll
// tries again. c.mu must be held.
func (c *worldietyClient) reopen(ctx context.Context, force bool) error {
	dsts, resolveErr := c.resolve(ctx)
	dst := c.dst
	if resolveErr != nil {
		if !force {
			return resolveErr
		}
	} else if !slices.Contains(dsts, c.dst) {
		// Keep the current address while the name still resolves to it, so
		// a round-robin answer in another order doesn't move the socket.
		dst = dsts[0]
	}
	if dst == c.dst && !force {
		return nil
	}
	r, err := c.open(dst)
	if err != nil {
		return errors.Join(resolveErr, fmt.Errorf("opening a socket for %v: %w", dst, err))
	}
	old, oldDst := c.r, c.dst
	c.r, c.dst = r, dst
	if err := old.Close(); err != nil {
		return errors.Join(resolveErr, fmt.Errorf("closing the socket for %v: %w", oldDst, err))
	}
	return resolveErr
}

// readObjects does the work of ReadObjects. c.mu must be held.
func (c *worldietyClient) readObjects(ctx context.Context, objs []ObjectConfig) ([]objectResult, error) {
	specs := make([]apdu.ReadAccessSpecification, len(objs))
	for i, o := range objs {
		specs[i] = apdu.ReadAccessSpecification{ObjectIdentifier: objectID(o), Properties: properties(o)}
	}
	if c.noRPM {
		return c.readEach(ctx, specs)
	}
	reads, err := readBatched(ctx, c.sendRPM, specs, 2*len(specs)+8)
	if err == nil {
		err = checkDecodable(reads)
	}
	if err == nil {
		c.rpmTimeouts = 0
		return fromReads(reads), nil
	}
	switch {
	case errors.Is(err, apdu.ErrAPDUTimeout):
		return c.afterRPMTimeout(ctx, err, specs)
	case isDeviceAnswer(err) || errors.Is(err, errBatchLimit) || isBadReply(err):
		// The device answered, just not usefully. Read this poll one
		// property at a time and try ReadPropertyMultiple again next poll.
		// Only "unrecognized service" says it never will work.
		var rej apdu.RemoteRejectAPDU
		if errors.As(err, &rej) && rej.RejectReason == apdu.RejectReasonUnrecognizedService {
			c.noRPM = true
		}
		c.rpmTimeouts = 0
		return c.readEach(ctx, specs)
	}
	return nil, err
}

func (c *worldietyClient) sendRPM(ctx context.Context, specs []apdu.ReadAccessSpecification) (apdu.ReadPropertyMultipleACK, error) {
	return c.r.ReadPropertyMultiple(ctx, c.addr(), apdu.ReadPropertyMultipleRequest{Specs: specs})
}

// afterRPMTimeout handles a ReadPropertyMultiple timeout. A timeout is
// ambiguous: the device may be down, or it may ignore a service it doesn't
// know. One ReadProperty of the first object's Present_Value tells them
// apart. Any answer to it, including a BACnet error, means the device is
// alive, so this poll is read with ReadProperty. After rpmTimeoutLimit such
// polls in a row the device is switched to ReadProperty for good. If the
// probe fails too, the device is down and the original error is returned,
// unless ctx is done. Then the probe failed because the poll was cancelled or
// ran out of time, so the probe's error is returned and the cancellation is
// not reported as a dead device.
func (c *worldietyClient) afterRPMTimeout(ctx context.Context, err error, specs []apdu.ReadAccessSpecification) ([]objectResult, error) {
	first := specs[0]
	_, rpErr := c.r.ReadProperty(ctx, c.addr(), apdu.ReadPropertyRequest{
		ObjectIdentifier:   first.ObjectIdentifier,
		PropertyIdentifier: first.Properties[0].PropertyIdentifier,
	})
	if rpErr != nil && !isDeviceAnswer(rpErr) {
		if ctx.Err() != nil {
			return nil, rpErr
		}
		return nil, err
	}
	c.rpmTimeouts++
	if c.rpmTimeoutLimit > 0 && c.rpmTimeouts >= c.rpmTimeoutLimit {
		c.noRPM = true
	}
	return c.readEach(ctx, specs)
}

// readEach reads every property with ReadProperty. A transport error ends the
// read; a device answer is recorded for that property.
func (c *worldietyClient) readEach(ctx context.Context, specs []apdu.ReadAccessSpecification) ([]objectResult, error) {
	reads := make([]objectRead, len(specs))
	for i, s := range specs {
		reads[i].Object = s.ObjectIdentifier
		for _, p := range s.Properties {
			ack, err := c.r.ReadProperty(ctx, c.addr(), apdu.ReadPropertyRequest{ObjectIdentifier: s.ObjectIdentifier, PropertyIdentifier: p.PropertyIdentifier})
			if err != nil && !isDeviceAnswer(err) {
				return nil, err
			}
			reads[i].Props = append(reads[i].Props, propertyRead{ID: p.PropertyIdentifier, Raw: ack.PropertyValue, Err: err})
		}
	}
	return fromReads(reads), nil
}

// isBadReply reports whether the device sent something for the request that
// the library could not use: a reply it couldn't decode, a PDU of the wrong
// kind, or the wrong service. The device is alive, so like a device answer
// this falls back for the poll rather than marking the device down.
func isBadReply(err error) bool {
	return errors.Is(err, apdu.ErrDecodeFailure) || errors.Is(err, apdu.ErrUnexpectedPDU) || errors.Is(err, apdu.ErrInvalidServiceChoice)
}

// isDeviceAnswer reports whether err is an answer from the device (Error,
// Reject or Abort) rather than a transport failure. The library's remote
// errors are value types.
func isDeviceAnswer(err error) bool {
	var (
		e apdu.RemoteErrorAPDU
		r apdu.RemoteRejectAPDU
		a apdu.RemoteAbortAPDU
	)
	return errors.As(err, &e) || errors.As(err, &r) || errors.As(err, &a)
}

// objectID builds the object identifier. Validate bounds the instance to 22
// bits and the type to supportedTypes, so this can't fail.
func objectID(o ObjectConfig) types.ObjectIdentifier {
	id, err := types.NewObjectIdentifier(supportedTypes[o.Type], o.Instance)
	if err != nil {
		panic(fmt.Sprintf("object %s %d passed Validate but is invalid: %v", o.Type, o.Instance, err))
	}
	return id
}

func properties(o ObjectConfig) []apdu.PropertyReference {
	props := []apdu.PropertyReference{
		{PropertyIdentifier: types.PropertyIdentifierPresentValue},
		{PropertyIdentifier: types.PropertyIdentifierStatusFlags},
	}
	switch supportedTypes[o.Type] {
	case types.ObjectTypeAnalogInput, types.ObjectTypeAnalogValue:
		props = append(props, apdu.PropertyReference{PropertyIdentifier: types.PropertyIdentifierUnits})
	}
	return props
}

// decodeValue decodes one property's encoded application value.
func decodeValue(p propertyRead) (encoding.ApplicationValue, error) {
	if p.Err != nil {
		return nil, p.Err
	}
	v, n, err := encoding.DecodeApplicationValue(p.Raw, 0)
	if err != nil {
		return nil, err
	}
	if n != len(p.Raw) {
		return nil, fmt.Errorf("%w: %d trailing bytes after property %v", apdu.ErrDecodeFailure, len(p.Raw)-n, p.ID)
	}
	return v, nil
}

// checkDecodable reports a ReadPropertyMultiple reply with an undecodable
// value as malformed, so the poll falls back to ReadProperty.
func checkDecodable(reads []objectRead) error {
	for _, o := range reads {
		for _, p := range o.Props {
			if p.Err != nil {
				continue
			}
			if _, err := decodeValue(p); err != nil {
				return fmt.Errorf("%w: object %v property %v: %v", apdu.ErrDecodeFailure, o.Object, p.ID, err)
			}
		}
	}
	return nil
}

func fromReads(reads []objectRead) []objectResult {
	out := make([]objectResult, len(reads))
	for i, r := range reads {
		o := &out[i]
		o.ValueErr = errors.New("missing Present_Value in reply")
		for _, p := range r.Props {
			v, err := decodeValue(p)
			switch p.ID {
			case types.PropertyIdentifierPresentValue:
				if err != nil {
					o.ValueErr = err
					continue
				}
				o.Value, o.ValueErr = presentValue(v)
			case types.PropertyIdentifierStatusFlags:
				if err == nil {
					if f, err := decodeStatusFlags(v); err == nil {
						o.Flags, o.HasFlags = f, true
					}
				}
			case types.PropertyIdentifierUnits:
				if err == nil {
					if u, err := decodeUnits(v); err == nil {
						o.Units = u
					}
				}
			}
		}
	}
	return out
}
