# OpenTelemetry instrumentation for PyModbus

**Status: development.** Stage 1 of [#80](https://github.com/otel-industrial/otel-industrial-resources/issues/80). Explicit client-side metric hooks, without monkey-patching, global instrumentation or an auto-instrumentation entry point. Python 3.10+, PyModbus 3.16.2–3.16.x. Install with `pip install -e ".[instruments]"`. Configure an OpenTelemetry SDK MeterProvider/exporter in the application.

```python
from opentelemetry.instrumentation.pymodbus import ClientMetrics
from pymodbus.client import AsyncModbusTcpClient

async def read_local_meter():
    metrics = ClientMetrics(include_unit_id=True, connection_tracking=True)
    client = AsyncModbusTcpClient("127.0.0.1", port=15020, **metrics.hooks())
    try:
        if await client.connect():
            return await client.read_holding_registers(0, count=1, device_id=1)
    finally:
        client.close()
        metrics.mark_disconnected()
```

Use one ClientMetrics instance per client. Existing `trace_pdu` and `trace_connect` callbacks can be passed to `hooks(...)`; the original callback is called once, its PDU return value and exceptions are preserved. Supply `trace_packet` directly to the client unchanged. Incoming PDUs are observed before application transformation and outgoing PDUs after it. Metric recording exceptions do not propagate through protocol callbacks.

## Provisional metrics

| Metric | Instrument | Unit | Attributes |
| --- | --- | --- | --- |
| `modbus.client.pdu.sent` | Counter | `{pdu}` | `modbus.function_code`, optional `modbus.unit_id` |
| `modbus.client.pdu.received` | Counter | `{pdu}` | same |
| `modbus.client.exception.responses` | Counter | `{response}` | same plus `modbus.exception_code` |
| `modbus.client.connection.events` | Counter, opt-in | `{event}` | `modbus.connected` (boolean) |
| `modbus.client.connections.observed` | UpDownCounter, opt-in | `{connection}` | none |

Function codes of exception responses are normalized to their base function. Unit IDs are opt-in, not equivalent to globally unique `device.id`. No addresses, raw frames, values, transaction IDs or network endpoints are emitted. Names remain provisional pending #11 and #89. PDU observations are not successful wire sends or logical requests; retries can increase the sent counter, timeouts may yield no received event. No spans, duration, timeout or retry counters are inferred.

Connection tracking is disabled by default. Synchronous TCP `connect()`/`close()` do not directly emit `trace_connect` in PyModbus 3.16.2; asynchronous explicit close can bypass the disconnect callback too. The balance measures observed state, not a live socket count. Call `mark_disconnected()` after explicit close (including on cancellation); it does not fabricate a callback event or call the application's callback. Repeated state observations do not change the balance. Without cleanup, the balance can remain stale. Do not enable connection tracking for clients lacking reliable connection callbacks. Server instrumentation and request-level hooks are out of scope.

## Test

Run `bash check.sh` (set `PYTHON=python3.12` to select Python). Unit tests exercise real SDK metric data with synthetic events. Loopback tests use actual PyModbus clients and a minimal independent MBAP test peer; no external device or vendor map. The peer is a test fixture, not a production server.
