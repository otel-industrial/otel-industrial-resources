"""OpenTelemetry instrumentation for asyncua, the Python OPC UA client library.

Built on the Observer interface that asyncua 2.1.0 added (asyncua.observer).
Call instrument_client() on each client to record a span per request.
AsyncuaInstrumentor doesn't instrument clients automatically yet.
"""

from typing import Collection

from opentelemetry.instrumentation.instrumentor import BaseInstrumentor

from opentelemetry.instrumentation.asyncua._observer import (
    OpenTelemetryObserver,
    instrument_client,
    uninstrument_client,
)
from opentelemetry.instrumentation.asyncua.package import _instruments
from opentelemetry.instrumentation.asyncua.version import __version__

__all__ = [
    "AsyncuaInstrumentor",
    "OpenTelemetryObserver",
    "instrument_client",
    "uninstrument_client",
    "__version__",
]


class AsyncuaInstrumentor(BaseInstrumentor):
    """Entry point for opentelemetry-instrument. Doesn't instrument clients yet:
    use instrument_client() for now."""

    def instrumentation_dependencies(self) -> Collection[str]:
        return _instruments

    def _instrument(self, **kwargs):
        pass

    def _uninstrument(self, **kwargs):
        pass
