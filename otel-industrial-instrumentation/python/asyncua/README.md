# OpenTelemetry instrumentation for asyncua

**Status: development.** This is a scaffold: the package installs and the
instrumentor can be enabled, but it doesn't record any telemetry yet.

OpenTelemetry instrumentation for
[asyncua](https://github.com/FreeOpcUa/opcua-asyncio), the Python OPC UA
client library. The work is tracked in
[#18](https://github.com/otel-industrial/otel-industrial-resources/issues/18).

The instrumentation will be built on the Observer interface added to asyncua
in [FreeOpcUa/opcua-asyncio#2027](https://github.com/FreeOpcUa/opcua-asyncio/pull/2027)
and released in asyncua 2.1.0, without monkey-patching or forking the library.
A client's observer is set on `client.uaclient.observer`; by default it is a
no-op, so there is no cost when the instrumentation isn't enabled.

## Planned mapping

To be agreed in
[#18](https://github.com/otel-industrial/otel-industrial-resources/issues/18).
Attribute names follow the industrial semantic conventions in
[semantic-conventions-industrial](../../../semantic-conventions-industrial)
once they are defined.

| asyncua Observer hook   | OpenTelemetry signal                   |
|-------------------------|----------------------------------------|
| `observe_request()`     | Client span per request, and a request duration histogram |
| `on_state_change()`     | Connection state                       |
| `on_subscription_event()` | Active subscriptions                 |
| `on_notification()`     | Received notifications counter         |

## Requirements

- Python 3.10 or later
- asyncua 2.1.0 or later

## Install from source

From this directory:

    pip install -e ".[instruments]"

## Usage

Once the instrumentation is implemented:

    from opentelemetry.instrumentation.asyncua import AsyncuaInstrumentor

    AsyncuaInstrumentor().instrument()

The package also registers an `opentelemetry_instrumentor` entry point, so
`opentelemetry-instrument` can enable it automatically.

## Test

From this directory:

    bash check.sh

This creates a virtual environment in `.venv`, installs the package with its
test dependencies and runs the tests.

## Contributing

Discuss the design in
[#18](https://github.com/otel-industrial/otel-industrial-resources/issues/18)
or in `#otel-industrial` on CNCF Slack. Please keep pull requests small, and
run `check.sh` before opening one.
