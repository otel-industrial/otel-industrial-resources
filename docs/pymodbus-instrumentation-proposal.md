# PyModbus client instrumentation — stage 1 proposal

Draft for scope discussion on [#80](https://github.com/otel-industrial/otel-industrial-resources/issues/80).
Baseline: 046d0488769bab6d4e4d6ce2b8a714f9c53c942b.
Related package scaffold: [#75](https://github.com/otel-industrial/otel-industrial-resources/pull/75), not yet merged when reviewed.

## Scope

Explicit composition of PyModbus client trace hooks at client construction; no
monkey-patching, request spans, request duration or timeout inference. Follow
the proposed package location otel-industrial-instrumentation/python/pymodbus/
after agreement on layout. Use a shared OpenTelemetry meter and one hook state
per client. Preserve existing application callbacks, PDU return values and
exceptions; do not modify trace_packet or inspect raw data.

## Proposed metrics (names subject to semantic convention review)

| Signal | Instrument | Meaning |
| --- | --- | --- |
| modbus.client.pdu.sent | Counter | Outgoing PDU hook observations, including retries; not confirmed wire sends |
| modbus.client.pdu.received | Counter | Incoming PDU hook observations; not successful logical requests |
| modbus.client.exception.responses | Counter | Incoming exception PDUs |
| modbus.client.connections.active | UpDownCounter, opt-in | Observed connection transition balance, not confirmed live sockets |

Attributes: provisional modbus.function_code (normalize exception response
function codes), modbus.exception_code on exception counter; modbus.unit_id
opt-in, consistent with existing receiver naming. No register addresses,
transaction IDs, payloads or endpoints in metric attributes. Coordinate names,
units and cardinality with #11. Connection events are not device-level events.

## Source observations

PyModbus v3.16.2 transaction manager invokes trace_pdu with (sending, pdu)
and uses its returned PDU. Existing callbacks may transform the PDU. Observe
incoming messages before the app callback and outgoing messages after it.
The synchronous TCP client's connect and close methods do not directly call
trace_connect. Async lifecycle including explicit close and connection failures
must be tested before claiming active-connection coverage. Retry attempts
can emit multiple PDU callbacks; timeout failures may have no incoming callback.

Sources:
- https://github.com/pymodbus-dev/pymodbus/blob/v3.16.2/pymodbus/transaction/transaction.py
- https://github.com/pymodbus-dev/pymodbus/blob/v3.16.2/pymodbus/client/tcp.py
- https://github.com/otel-industrial/otel-industrial-resources/blob/main/otel-industrial-collector/receiver/modbusreceiver/metadata.yaml

## Qualification

Independent prototype: Python 3.13 and OpenTelemetry SDK InMemoryMetricReader
with simulated PDU and connection events. Re-run on 2026-12-08: 14 passed.
This is not evidence of real PyModbus integration. PyModbus is not installed
in the current prototype environment.

Next gates:
1. Confirm maintainer scope and package/metric naming. Coordinate with #75 and #11.
2. Add package structure, supported dependency bounds, tests and explicit docs.
3. Local loopback PyModbus simulator: normal reads, exception replies, retries,
   timeouts, failed connection, explicit close and reconnect; prove callbacks
   are preserved. Do not emit unsupported connection metrics.
4. Test real SDK metric data, multi-client aggregation and cardinality limits,
   instrumentation exceptions, optional dependencies and supported Python matrix.
5. Review diff and submit narrow upstream PR with actual test results.

No live industrial systems or deployment changes. No production-readiness claim.
