# OpenTelemetry instrumentation for asyncua

**Status: development.** Records a client span for each OPC UA request.
Names are provisional and may change.

OpenTelemetry instrumentation for
[asyncua](https://github.com/FreeOpcUa/opcua-asyncio), the Python OPC UA
client library. The work is tracked in
[#18](https://github.com/otel-industrial/otel-industrial-resources/issues/18).

The instrumentation is built on the Observer interface added to asyncua
in [FreeOpcUa/opcua-asyncio#2027](https://github.com/FreeOpcUa/opcua-asyncio/pull/2027)
and released in asyncua 2.1.0, without monkey-patching or forking the library.
A client's observer is set on `client.uaclient.observer`; by default it is a
no-op, so there is no cost when the instrumentation isn't enabled.

## Mapping

Attribute names are provisional. They will follow the industrial semantic
conventions in
[semantic-conventions-industrial](../../../semantic-conventions-industrial)
once they are defined
([#89](https://github.com/otel-industrial/otel-industrial-resources/issues/89)).

| asyncua Observer hook   | OpenTelemetry signal                   | Status  |
|-------------------------|----------------------------------------|---------|
| `observe_request()`     | Client span per request                | Done    |
| `observe_request()`     | Request duration histogram             | Planned |
| `on_state_change()`     | Connection state                       | Planned |
| `on_subscription_event()` | Active subscriptions                 | Planned |
| `on_notification()`     | Received notifications counter         | Planned |

### Request spans

Each service request that the client sends (for example `ReadRequest` or
`BrowseRequest`) gets a span:

| Field | Value |
|-------|-------|
| Name | The request type, for example `ReadRequest` |
| Kind | `CLIENT` |
| `opcua.request.type` | The request type (provisional) |
| `error.type` | The exception class, when the request raises, for example `TimeoutError` or `asyncio.exceptions.CancelledError` (the same value as the exception event's `exception.type`) |
| Status | `ERROR` when the request raises, with the exception recorded as an event |

The span is current while the request runs, so spans started inside it are
its children. Its duration includes waiting for a free request slot when the
client limits concurrent requests.

Known limitations:

- A request that succeeds at the service level but returns bad status codes
  for some operations (for example a `ReadRequest` for an unknown node) is
  not marked as an error. The per-operation results are in the response,
  which the Observer interface doesn't see.
- Messages that don't go through the client's request path, such as
  `OpenSecureChannel` and `GetEndpoints`, don't get spans.
- A request that is cancelled (for example when the client disconnects while
  a background keepalive read is in flight) is recorded as an error, as the
  semantic conventions require for operations that end with an exception.
  Filter on `error.type` if you don't want to alert on these.

## Requirements

- Python 3.10 or later
- asyncua 2.1.0 or later

## Install from source

From this directory:

    pip install -e ".[instruments]"

## Usage

Configure an OpenTelemetry SDK tracer provider in your application, then
instrument each client:

    from asyncua import Client
    from opentelemetry.instrumentation.asyncua import instrument_client

    client = Client("opc.tcp://localhost:4840/")
    instrument_client(client)

    async with client:
        ...

`instrument_client()` takes an optional `tracer_provider`. If the client
already has an observer, it is kept and still called. `uninstrument_client()`
restores it.

The package also registers an `opentelemetry_instrumentor` entry point, but
`AsyncuaInstrumentor().instrument()` doesn't instrument clients automatically
yet. That will come in a later pull request.

## Test

From this directory:

    bash check.sh

This creates a virtual environment in `.venv`, installs the package with its
test dependencies and runs the tests. The tests include a real asyncua client
and server on 127.0.0.1; they don't contact any other host.

## Contributing

Discuss the design in
[#18](https://github.com/otel-industrial/otel-industrial-resources/issues/18)
or in `#otel-industrial` on CNCF Slack. Please keep pull requests small, and
run `check.sh` before opening one.
