from types import SimpleNamespace

import pytest
from opentelemetry.sdk.metrics import MeterProvider
from opentelemetry.sdk.metrics.export import InMemoryMetricReader

from opentelemetry.instrumentation.pymodbus import ClientMetrics


@pytest.fixture
def setup():
    reader = InMemoryMetricReader()
    provider = MeterProvider(metric_readers=[reader])
    yield provider.get_meter('osc03a'), reader
    provider.shutdown()


def pdu(fc=3, unit=1, code=0):
    return SimpleNamespace(function_code=fc, dev_id=unit, exception_code=code,
                           address=42, transaction_id=123, registers=[999])


def points(reader, name):
    data = reader.get_metrics_data()
    if data is None:
        return []
    return [pt for r in data.resource_metrics for s in r.scope_metrics
            for m in s.metrics if m.name == name for pt in m.data.data_points]


def test_send_and_receive(setup):
    meter, reader = setup
    hook = ClientMetrics(meter).hooks()['trace_pdu']
    x = pdu()
    assert hook(True, x) is x
    assert hook(False, x) is x
    for direction in ('sent', 'received'):
        pt, = points(reader, f'modbus.client.pdu.{direction}')
        assert pt.value == 1
        assert dict(pt.attributes) == {'modbus.function_code': 3}


def test_retry_counts_pdu_not_requests(setup):
    meter, reader = setup
    hook = ClientMetrics(meter).hooks()['trace_pdu']
    for _ in range(3):
        hook(True, pdu())
    hook(False, pdu())
    assert points(reader, 'modbus.client.pdu.sent')[0].value == 3
    assert points(reader, 'modbus.client.pdu.received')[0].value == 1


def test_exception_normalized_and_opt_in_unit(setup):
    meter, reader = setup
    ClientMetrics(meter, include_unit_id=True).hooks()['trace_pdu'](False, pdu(0x83, 17, 2))
    pt, = points(reader, 'modbus.client.exception.responses')
    assert pt.value == 1
    assert dict(pt.attributes) == {'modbus.function_code': 3, 'modbus.unit_id': 17, 'modbus.exception_code': 2}
    assert dict(points(reader, 'modbus.client.pdu.received')[0].attributes) == {'modbus.function_code': 3, 'modbus.unit_id': 17}


def test_callbacks_preserve_transformations(setup):
    meter, reader = setup
    changed = pdu(4)
    calls = []
    def callback(sending, original):
        calls.append((sending, original))
        return changed
    h = ClientMetrics(meter).hooks(trace_pdu=callback)['trace_pdu']
    original = pdu(3)
    assert h(True, original) is changed
    assert h(False, original) is changed
    assert calls == [(True, original), (False, original)]
    assert points(reader, 'modbus.client.pdu.sent')[0].attributes['modbus.function_code'] == 4
    assert points(reader, 'modbus.client.pdu.received')[0].attributes['modbus.function_code'] == 3


def test_application_exceptions_propagate(setup):
    meter, reader = setup
    def broken(*args):
        raise RuntimeError('application error')
    h = ClientMetrics(meter).hooks(trace_pdu=broken, trace_connect=broken)
    with pytest.raises(RuntimeError, match='application error'):
        h['trace_pdu'](True, pdu())
    with pytest.raises(RuntimeError, match='application error'):
        h['trace_connect'](True)
    assert points(reader, 'modbus.client.pdu.sent') == []


def test_connections_opt_in_deduplicated(setup):
    meter, reader = setup
    called = []
    h = ClientMetrics(meter, connection_tracking=True).hooks(trace_connect=called.append)['trace_connect']
    for state in (False, True, True):
        h(state)
    assert points(reader, 'modbus.client.connections.observed')[0].value == 1
    for state in (False, False):
        h(state)
    assert points(reader, 'modbus.client.connections.observed')[0].value == 0
    assert called == [False, True, True, False, False]


def test_connections_disabled_default(setup):
    meter, reader = setup
    ClientMetrics(meter).hooks()['trace_connect'](True)
    assert points(reader, 'modbus.client.connections.observed') == []


def test_multiple_clients_aggregate(setup):
    meter, reader = setup
    a, b = [ClientMetrics(meter, connection_tracking=True).hooks()['trace_connect'] for _ in range(2)]
    a(True); b(True); a(False)
    assert points(reader, 'modbus.client.connections.observed')[0].value == 1


@pytest.mark.parametrize('bad', [None, '3', -1, 256, True])
def test_malformed_pdu_does_not_break_callback(setup, bad):
    meter, reader = setup
    x = pdu(bad)
    assert ClientMetrics(meter).hooks()['trace_pdu'](True, x) is x
    assert points(reader, 'modbus.client.pdu.sent') == []


def test_metric_failure_does_not_break_protocol():
    class Counter:
        def add(self, *args, **kwargs):
            raise RuntimeError('telemetry unavailable')
    class Meter:
        def create_counter(self, *args, **kwargs):
            return Counter()
    x = pdu()
    assert ClientMetrics(Meter()).hooks()['trace_pdu'](True, x) is x


def test_explicit_close_does_not_invent_callback(setup):
    meter, reader = setup
    metrics = ClientMetrics(meter, connection_tracking=True)
    seen = []
    hook = metrics.hooks(trace_connect=seen.append)['trace_connect']
    hook(True)
    metrics.mark_disconnected()
    metrics.mark_disconnected()
    assert points(reader, 'modbus.client.connections.observed')[0].value == 0
    pt, = points(reader, 'modbus.client.connection.events')
    assert pt.value == 1
    assert dict(pt.attributes) == {'modbus.connected': True}
    assert seen == [True]
