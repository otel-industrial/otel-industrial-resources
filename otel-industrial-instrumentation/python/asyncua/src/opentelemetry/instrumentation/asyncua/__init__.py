"""OpenTelemetry instrumentation for asyncua, the Python OPC UA client library.

Scaffold only: instrumenting does nothing yet. The instrumentation will be
built on the Observer interface that asyncua 2.1.0 added (asyncua.observer).
"""

from typing import Collection

from opentelemetry.instrumentation.instrumentor import BaseInstrumentor

from opentelemetry.instrumentation.asyncua.package import _instruments
from opentelemetry.instrumentation.asyncua.version import __version__

__all__ = ["AsyncuaInstrumentor", "__version__"]


class AsyncuaInstrumentor(BaseInstrumentor):
    """Instruments asyncua clients. Not implemented yet."""

    def instrumentation_dependencies(self) -> Collection[str]:
        return _instruments

    def _instrument(self, **kwargs):
        pass

    def _uninstrument(self, **kwargs):
        pass
