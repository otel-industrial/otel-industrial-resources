from opentelemetry.instrumentation.asyncua import AsyncuaInstrumentor


def test_dependencies():
    assert AsyncuaInstrumentor().instrumentation_dependencies() == ("asyncua >= 2.1.0",)


def test_instrument_and_uninstrument():
    instrumentor = AsyncuaInstrumentor()
    instrumentor.instrument()
    assert instrumentor.is_instrumented_by_opentelemetry
    instrumentor.uninstrument()
    assert not instrumentor.is_instrumented_by_opentelemetry
