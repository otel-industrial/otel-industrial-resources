# BACnet Receiver Design Notes

This document captures the goals, design decisions and roadmap behind the
BACnet receiver. User-facing documentation lives in [README.md](./README.md).

## Goals

- Read telemetry from BACnet/IP devices (ASHRAE 135, ISO 16484-5), such as
  building management controllers, sensors and meters.
- Map object values and status flags to OpenTelemetry metrics with predictable,
  bounded cardinality.
- Stay read-only and conservative towards devices on building and OT networks.
- Follow OpenTelemetry Collector receiver design patterns.

## Design Considerations

- **BACnet client library.** Decision: using
  [`worldiety/bacnet`](https://github.com/worldiety/bacnet), BSD-2-Clause
  pure Go with no dependencies outside the standard library. The receiver
  uses its low-level path: its own UDP socket on an ephemeral port, handed to
  the library's runtime, and the library's APDU client. The library's
  convenience constructors bind UDP 47808 and replace its process-wide
  logger without locking, so they are never called. The library has no
  ReadPropertyMultiple batching, so the receiver batches itself. The library
  is confined to `client.go`, `wire.go`, `rpm.go`, `decode.go`,
  `internal/bvlcconn` and the object-type constants in `config.go`, so a swap
  touches only those (plus the test device in `internal/bacnettest`).
- **Read-only scope.** The receiver only sends ReadProperty and
  ReadPropertyMultiple. It never writes, and never sends device or network
  management services.
- **Unicast, no discovery.** Each receiver polls one device at a configured
  address and device instance. The client binds an ephemeral local port, so it
  doesn't compete for UDP 47808 with other BACnet software on the host. Who-Is
  discovery is a roadmap item.
- **Explicit object list.** Every object is declared in config with its type
  and instance. Supported types are analog, binary and multi-state, each in its
  input and value variants.
- **Batched reads with a fallback.** Each poll reads `Present_Value` and
  `Status_Flags` for every object, plus `Units` for analog objects, with
  ReadPropertyMultiple batched within a 480-octet default APDU size, halving
  a batch whose reply doesn't fit. A device that rejects ReadPropertyMultiple
  as an unrecognized service is switched to one ReadProperty per property
  until it next stops answering. A device that doesn't answer
  ReadPropertyMultiple while still answering ReadProperty is switched after
  `rpm_timeouts_before_fallback` consecutive polls (default 3); until then
  each such poll falls back on its own. Any other device answer to
  ReadPropertyMultiple, including a reply that can't be decoded or a PDU of
  the wrong kind, falls back for that poll only.
- **Error classification.** A BACnet Error, Reject or Abort on
  `Present_Value` skips only that object. An error on `Status_Flags` or
  `Units` skips only that property, and the value is still reported. A
  transport error, or a ReadPropertyMultiple timeout that a ReadProperty probe
  finds the device doesn't answer either, ends the poll and reports the
  device down. The UDP socket is kept, since BACnet/IP is connectionless,
  and later polls are skipped until the `reconnect_on_failure` backoff has
  passed. The missed poll also resets the ReadProperty fallback and its
  timeout count, and resolves the endpoint again. A new socket is opened
  only when the current address is no longer among the name's IPv4
  addresses, so a round-robin answer in another order doesn't move it, and
  a resolution failure keeps the current address.
- **Keeping the receive loop alive.** The library's receive loop ends for
  good on the first datagram it can't decode, and on any socket read error.
  The socket is bound to all interfaces, so any host could end it with one
  packet. The receiver hands the library a socket wrapper that drops
  datagrams not from the device's IP, and datagrams the library's own frame
  decoder (`bip.DecodeFrame`) rejects, so the loop only sees frames it
  accepts. The wrapper checks the source IP only, not the port. Its only job
  is to keep stray frames from ending the loop, not to decide which replies
  count: the library itself matches each reply to its request by IP and
  port. So a device that replies from a port other than the one it was
  polled on still reads as down. If the loop ends anyway, the poll
  that notices it (the one it ended during, or the next one) fails and opens
  a new socket and runtime, so the device is not reported down until a
  restart. The wrapper lives in `internal/bvlcconn`. The test device and the
  simulator use it too, with no sender check, since a device takes requests
  from anyone.
- **Shared connection handling.** The lazy connection, failure backoff,
  per-device poll limit and partial scrape errors come from the shared
  `industrialscraper` module, so they behave the same in every industrial
  receiver.
- **Value mapping.** Analog values are reported as is. Binary values are
  reported as 0 or 1, and multi-state values as the state number.
  `Units` is reported as the standard engineering-unit name (for example
  `degrees-celsius`), since metric units are fixed per metric.
- **Status flags as their own metric.** `Status_Flags` is reported as one 0/1
  point per flag (`in_alarm`, `fault`, `overridden`, `out_of_service`), so a
  flag change doesn't change the value series' attributes.

## Testing

- **Unit tests** run with no Docker. The adapter's fallback logic is tested
  against a scripted reader. Wire behavior is tested against an in-process
  device built on the library's server hooks, and against an independent
  responder written from the raw frame layout with no BACnet library, which
  scripts Reject, Error, Abort, malformed replies and silence.
- **Interop tests** (build tag `interop`, `make interop`) run the same scrape
  against four stacks, each built from upstream source by a Dockerfile in
  `testdata/interop/` and serving the same fixture:
  - bacnet-stack 1.4.2 (C)
  - BACpypes3 0.1.0 (Python)
  - ulbios/bacnet (Go, pinned to a pseudo-version in its Dockerfile). It
    doesn't implement ReadPropertyMultiple, so it exercises the ReadProperty
    fallback.
  - the simulator in `cmd/simulator`

  The peers' base images are pinned by digest. Transitive dependencies (the
  pip packages BACpypes3 pulls in, the ulbios `go.sum`) are not pinned.

  Fixture gaps, as recorded in `interop_test.go`:
  - ulbios has no bit-string encoder, so its wrapper serves `Status_Flags`
    only on Analog Input 1 and Analog Value 1, through a generic object
    type. The other four objects report no flags.
  - The peers that do implement ReadPropertyMultiple are only checked for
    not being switched to ReadProperty (`noRPM` stays false). The test
    doesn't prove they answered ReadPropertyMultiple.
  - The other three peers serve `Status_Flags` on all six objects.
  - Objects 2 to 5 (the binary and multi-state objects) are checked by value
    only.

  CI runs the same tests through `.github/workflows/bacnet-interop.yml`.

## Known limitations

- One device per receiver instance.
- `Reliability` isn't read. The `fault` status flag carries the same signal.
- No COV (change of value) subscriptions; values are polled.
- No BACnet MS/TP. Serial devices are reachable only through a BACnet/IP
  router.

## Roadmap

The items below are follow-up milestones, not commitments with dates.

- **Who-Is/I-Am discovery.**
- **COV subscriptions** for objects that support them.
- **`Reliability`** reported alongside the status flags.
- **Multiple devices per receiver instance.**
- **Accumulator and Loop objects.**
