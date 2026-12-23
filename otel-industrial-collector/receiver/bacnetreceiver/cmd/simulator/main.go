// Command simulator serves the BACnet receiver's test fixture on BACnet/IP,
// for local runs and the interop tests.
package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"

	baclog "github.com/worldiety/bacnet/common/log"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/bacnetreceiver/internal/bacnettest"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:47808", "UDP address to listen on")
	flag.Parse()

	// The library logs to stdout by default; keep stdout for the ready line.
	// Once shutdown starts, the library's read loop logs a closed-socket error
	// that is expected, so the filter drops records from then on.
	var shuttingDown atomic.Bool
	baclog.Logger = slog.New(newShutdownFilter(slog.NewTextHandler(os.Stderr, nil), &shuttingDown))

	// Register before the device exists so a signal sent right after the ready
	// line cannot hit the default handler.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)

	d, err := bacnettest.NewDevice(*addr, bacnettest.Fixture())
	if err != nil {
		fmt.Fprintf(os.Stderr, "simulator: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("{\"event\":\"ready\",\"peer\":\"simulator\",\"addr\":%q,\"device\":%d}\n", d.Addr(), bacnettest.DeviceInstance)

	<-sig
	shuttingDown.Store(true)
	if err := d.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "simulator: close: %v\n", err)
		os.Exit(1)
	}
}
