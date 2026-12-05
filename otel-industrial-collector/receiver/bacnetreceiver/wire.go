package bacnetreceiver

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"time"

	bacnet "github.com/worldiety/bacnet"
	"github.com/worldiety/bacnet/apdu"
	baclog "github.com/worldiety/bacnet/common/log"
	"go.uber.org/zap"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/bacnetreceiver/internal/bvlcconn"
)

var libraryLoggerOnce sync.Once

// setLibraryLogger points the library's package-global logger at l, once per
// process. The library reads the global without synchronization, so this
// must run before the first runtime is built. Every library line is logged
// at DEBUG: the library logs routine device answers (Error, Reject, Abort,
// timeouts) at ERROR, and the receiver reports those itself. The global is
// shared by every receiver instance, so with more than one BACnet receiver
// the library's lines carry the first receiver's logger fields.
func setLibraryLogger(l *zap.Logger) {
	libraryLoggerOnce.Do(func() { baclog.Logger = slog.New(&debugHandler{l: l}) })
}

// debugHandler is a slog.Handler that writes every record to a zap logger at
// DEBUG, keeping the library's level as a field.
type debugHandler struct {
	l     *zap.Logger
	group string
}

func (h *debugHandler) Enabled(context.Context, slog.Level) bool {
	return h.l.Core().Enabled(zap.DebugLevel)
}

func (h *debugHandler) Handle(_ context.Context, r slog.Record) error {
	fields := make([]zap.Field, 0, r.NumAttrs()+1)
	fields = append(fields, zap.String("library_level", r.Level.String()))
	r.Attrs(func(a slog.Attr) bool {
		fields = append(fields, h.field(a))
		return true
	})
	h.l.Debug(r.Message, fields...)
	return nil
}

func (h *debugHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	fields := make([]zap.Field, len(attrs))
	for i, a := range attrs {
		fields[i] = h.field(a)
	}
	return &debugHandler{l: h.l.With(fields...), group: h.group}
}

func (h *debugHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	if h.group != "" {
		name = h.group + "." + name
	}
	return &debugHandler{l: h.l, group: name}
}

func (h *debugHandler) field(a slog.Attr) zap.Field {
	key := a.Key
	if h.group != "" {
		key = h.group + "." + key
	}
	return zap.Any(key, a.Value.Resolve().Any())
}

// libraryRuntime is one library client runtime on its own ephemeral UDP
// socket, so the receiver never competes for UDP 47808 with other BACnet
// software on the host. Never build one with the library's client.New or
// bacnet.NewClientRuntime: both bind 47808, and client.New also reassigns
// the library's global logger without synchronization.
type libraryRuntime struct {
	conn   *net.UDPConn
	rt     *bacnet.ClientRuntime
	cancel context.CancelFunc
	done   chan struct{} // closed when the receive loop ends
	runErr error         // why the loop ended; written before done is closed

	closeOnce sync.Once
	closeErr  error
}

// newDeviceConn wraps the socket the library's runtime reads from. It passes
// on only datagrams from the device's IP that the library's own frame decoder
// accepts, so stray frames can't end the receive loop. It checks the IP only:
// the library matches each reply to its request by IP and port anyway, so a
// reply from another port gets through here but matches no request, and the
// request times out.
func newDeviceConn(conn *net.UDPConn, peer netip.Addr) *bvlcconn.Conn {
	peer = peer.Unmap()
	return bvlcconn.New(conn, func(from netip.Addr) bool { return from == peer })
}

// newLibraryRuntime opens the socket and starts the runtime's receive loop,
// which takes replies only from peer's IP. Each request gets one attempt: the poll
// interval is the retry.
func newLibraryRuntime(timeout time.Duration, peer netip.AddrPort) (*libraryRuntime, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		return nil, err
	}
	cfg := bacnet.DefaultClientRuntimeConfig()
	cfg.ASE.InvokeTimeout = timeout
	cfg.ASE.APDURetries = 0
	rt, err := bacnet.NewClientRuntimeWithConn(newDeviceConn(conn, peer.Addr()), cfg)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &libraryRuntime{conn: conn, rt: rt, cancel: cancel, done: make(chan struct{})}
	go func() {
		r.runErr = rt.Run(ctx)
		close(r.done)
	}()
	return r, nil
}

// stopped reports, without blocking, whether the receive loop has ended. It
// ends on Close, and on a read error from the socket. After that no reply is
// ever delivered, so the runtime must be replaced.
func (r *libraryRuntime) stopped() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

func (r *libraryRuntime) client() apdu.Client { return r.rt.Client() }

func (r *libraryRuntime) localPort() int { return r.conn.LocalAddr().(*net.UDPAddr).Port }

// Close stops the receive loop, waits for it, then closes the runtime and
// its socket. Run closes the transport when its context ends, so the runtime's
// own close and ours report net.ErrClosed. That means the socket is already
// released, not a failure, so each such error is dropped on its own and any
// other error is still returned. If the receive loop had already ended on
// its own, the error it ended with is returned too. Close is safe for
// concurrent and repeated calls: the first does the work and every call
// returns its result.
func (r *libraryRuntime) Close() error {
	r.closeOnce.Do(func() {
		r.cancel()
		<-r.done
		// Run returns the cancellation just requested, which is not a
		// failure. Any other error ended the loop before Close.
		runErr := r.runErr
		if errors.Is(runErr, context.Canceled) {
			runErr = nil
		}
		r.closeErr = errors.Join(runErr, ignoreClosed(r.rt.Close()), ignoreClosed(r.conn.Close()))
	})
	return r.closeErr
}

// ignoreClosed maps an already-closed error to nil and passes others through.
func ignoreClosed(err error) error {
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}
