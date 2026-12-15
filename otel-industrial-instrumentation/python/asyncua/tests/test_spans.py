import asyncio
import socket
from contextlib import contextmanager
from types import SimpleNamespace

import pytest
from asyncua import Client, Server, ua
from asyncua.observer import NULL_OBSERVER, Observer
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import SimpleSpanProcessor
from opentelemetry.sdk.trace.export.in_memory_span_exporter import InMemorySpanExporter
from opentelemetry.trace import SpanKind, StatusCode

from opentelemetry.instrumentation.asyncua import (
    OpenTelemetryObserver,
    instrument_client,
    uninstrument_client,
)


@pytest.fixture
def tracing():
    exporter = InMemorySpanExporter()
    provider = TracerProvider()
    provider.add_span_processor(SimpleSpanProcessor(exporter))
    yield provider, exporter
    provider.shutdown()


class ReadRequest:
    pass


def fake_client(observer=NULL_OBSERVER):
    return SimpleNamespace(uaclient=SimpleNamespace(observer=observer))


def test_span_per_request(tracing):
    provider, exporter = tracing
    client = fake_client()
    observer = instrument_client(client, tracer_provider=provider)
    with observer.observe_request(ReadRequest()):
        pass
    span, = exporter.get_finished_spans()
    assert span.name == "ReadRequest"
    assert span.kind is SpanKind.CLIENT
    assert dict(span.attributes) == {"opcua.request.type": "ReadRequest"}
    assert span.status.status_code is StatusCode.UNSET


def test_error_is_recorded_and_reraised(tracing):
    provider, exporter = tracing
    observer = instrument_client(fake_client(), tracer_provider=provider)
    with pytest.raises(TimeoutError):
        with observer.observe_request(ReadRequest()):
            raise TimeoutError("no response")
    span, = exporter.get_finished_spans()
    assert span.status.status_code is StatusCode.ERROR
    assert span.status.description == "no response"
    assert span.attributes["error.type"] == "TimeoutError"
    event, = span.events
    assert event.name == "exception"


def test_error_type_matches_exception_type(tracing):
    provider, exporter = tracing
    observer = instrument_client(fake_client(), tracer_provider=provider)
    with pytest.raises(asyncio.CancelledError):
        with observer.observe_request(ReadRequest()):
            raise asyncio.CancelledError()
    span, = exporter.get_finished_spans()
    assert span.attributes["error.type"] == "asyncio.exceptions.CancelledError"
    assert span.events[0].attributes["exception.type"] == span.attributes["error.type"]


def test_request_span_is_current_while_request_runs(tracing):
    provider, exporter = tracing
    tracer = provider.get_tracer("test")
    observer = instrument_client(fake_client(), tracer_provider=provider)
    with tracer.start_as_current_span("parent"):
        with observer.observe_request(ReadRequest()):
            with tracer.start_as_current_span("child"):
                pass
    child, request, parent = exporter.get_finished_spans()
    assert request.parent.span_id == parent.context.span_id
    assert child.parent.span_id == request.context.span_id


def test_existing_observer_is_kept(tracing):
    provider, exporter = tracing
    calls = []

    class AppObserver(Observer):
        @contextmanager
        def observe_request(self, request):
            calls.append("request")
            yield

        def on_state_change(self, state):
            calls.append(("state", state))

        def on_subscription_event(self, subscription_id, event):
            calls.append(("subscription", subscription_id, event))

        def on_notification(self, subscription_id, event_count):
            calls.append(("notification", subscription_id, event_count))

    app = AppObserver()
    client = fake_client(app)
    observer = instrument_client(client, tracer_provider=provider)
    with observer.observe_request(ReadRequest()):
        pass
    observer.on_state_change("connected")
    observer.on_subscription_event(1, "created")
    observer.on_notification(1, 3)
    assert calls == ["request", ("state", "connected"), ("subscription", 1, "created"),
                     ("notification", 1, 3)]
    assert len(exporter.get_finished_spans()) == 1
    uninstrument_client(client)
    assert client.uaclient.observer is app


def test_instrument_twice_and_uninstrument(tracing):
    provider, _ = tracing
    client = fake_client()
    first = instrument_client(client, tracer_provider=provider)
    assert instrument_client(client, tracer_provider=provider) is first
    assert isinstance(client.uaclient.observer, OpenTelemetryObserver)
    uninstrument_client(client)
    assert client.uaclient.observer is NULL_OBSERVER
    uninstrument_client(client)
    assert client.uaclient.observer is NULL_OBSERVER


def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def test_loopback_client_and_server(tracing):
    """A real asyncua Client against an in-process asyncua Server on loopback."""
    provider, exporter = tracing

    async def run():
        url = f"opc.tcp://127.0.0.1:{free_port()}/"
        server = Server()
        await server.init()
        server.set_endpoint(url)
        async with server:
            client = Client(url, timeout=5)
            instrument_client(client, tracer_provider=provider)
            async with client:
                node = client.get_node(ua.ObjectIds.Server_ServerStatus_State)
                assert await node.read_value() == ua.ServerState.Running

    asyncio.run(run())
    names = [span.name for span in exporter.get_finished_spans()]
    for expected in ("CreateSessionRequest", "ActivateSessionRequest", "ReadRequest"):
        assert expected in names
    assert all(span.kind is SpanKind.CLIENT for span in exporter.get_finished_spans())
