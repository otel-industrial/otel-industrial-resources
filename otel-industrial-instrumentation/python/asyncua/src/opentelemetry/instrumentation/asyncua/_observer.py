"""A span per asyncua client request, built on asyncua's Observer interface."""

from __future__ import annotations

from collections.abc import Iterator
from contextlib import AbstractContextManager, contextmanager
from typing import Any

from asyncua.observer import NULL_OBSERVER, Observer

from opentelemetry.trace import SpanKind, Status, StatusCode, Tracer, TracerProvider, get_tracer

from opentelemetry.instrumentation.asyncua.version import __version__

# Provisional, until the industrial semantic conventions define OPC UA names (#89).
ATTR_REQUEST_TYPE = "opcua.request.type"
ATTR_ERROR_TYPE = "error.type"


def _error_type(exc: BaseException) -> str:
    """The exception's class name, the same way the SDK sets exception.type.

    For example asyncio.exceptions.CancelledError, or TimeoutError for built-ins.
    """
    module = type(exc).__module__
    qualname = type(exc).__qualname__
    return f"{module}.{qualname}" if module and module != "builtins" else qualname


class OpenTelemetryObserver(Observer):
    """Records a CLIENT span for each OPC UA service request.

    The span is opened around the request, so it is the current span while
    the request runs. Another observer that was already set on the client is
    kept and called inside the span.
    """

    def __init__(self, tracer: Tracer, inner: Observer = NULL_OBSERVER):
        self._tracer = tracer
        self._inner = inner

    @property
    def inner(self) -> Observer:
        return self._inner

    def observe_request(self, request: Any) -> AbstractContextManager[None]:
        return self._span(request)

    @contextmanager
    def _span(self, request: Any) -> Iterator[None]:
        request_type = type(request).__name__
        with self._tracer.start_as_current_span(
            request_type,
            kind=SpanKind.CLIENT,
            attributes={ATTR_REQUEST_TYPE: request_type},
            record_exception=False,
            set_status_on_exception=False,
        ) as span:
            try:
                with self._inner.observe_request(request):
                    yield
            except BaseException as exc:
                if span.is_recording():
                    span.record_exception(exc)
                    span.set_attribute(ATTR_ERROR_TYPE, _error_type(exc))
                    span.set_status(Status(StatusCode.ERROR, str(exc) or None))
                raise

    def on_state_change(self, state: Any) -> None:
        self._inner.on_state_change(state)

    def on_subscription_event(self, subscription_id: int | None, event: Any) -> None:
        self._inner.on_subscription_event(subscription_id, event)

    def on_notification(self, subscription_id: int | None, event_count: int) -> None:
        self._inner.on_notification(subscription_id, event_count)


def instrument_client(client: Any, tracer_provider: TracerProvider | None = None) -> OpenTelemetryObserver:
    """Record a span for each request that `client` sends.

    Safe to call more than once: a client that is already instrumented is
    returned unchanged.
    """
    uaclient = client.uaclient
    current = uaclient.observer
    if isinstance(current, OpenTelemetryObserver):
        return current
    tracer = get_tracer(__name__, __version__, tracer_provider)
    observer = OpenTelemetryObserver(tracer, current)
    uaclient.observer = observer
    return observer


def uninstrument_client(client: Any) -> None:
    """Stop recording spans for `client` and restore its previous observer."""
    uaclient = client.uaclient
    if isinstance(uaclient.observer, OpenTelemetryObserver):
        uaclient.observer = uaclient.observer.inner
