"""Actual PyModbus clients against a minimal independent loopback TCP peer."""
import asyncio
import struct

import pytest
from opentelemetry.sdk.metrics import MeterProvider
from opentelemetry.sdk.metrics.export import InMemoryMetricReader
from pymodbus.client import AsyncModbusTcpClient, ModbusTcpClient
from pymodbus.exceptions import ModbusIOException

from opentelemetry.instrumentation.pymodbus import ClientMetrics


async def peer(reader, writer):
    attempts = 0
    try:
        while True:
            header = await reader.readexactly(7)
            tid, protocol, length, unit = struct.unpack(">HHHB", header)
            assert protocol == 0
            fc, address, count = struct.unpack(">BHH", await reader.readexactly(length - 1))
            assert fc == 3 and count == 1
            if address == 30:
                continue  # Deliberately no reply (timeout).
            if address == 20:
                attempts += 1
                if attempts == 1:
                    continue  # First attempt dropped, retry receives a reply.
            pdu = bytes([0x83, 2]) if address == 10 else struct.pack(">BBH", 3, 2, 230)
            writer.write(struct.pack(">HHHB", tid, 0, len(pdu) + 1, unit) + pdu)
            await writer.drain()
    except asyncio.IncompleteReadError:
        pass
    finally:
        writer.close()
        await writer.wait_closed()


def points(reader, name):
    data = reader.get_metrics_data()
    if data is None:
        return []
    return [p for r in data.resource_metrics for s in r.scope_metrics
            for m in s.metrics if m.name == name for p in m.data.data_points]


def test_async_real_tcp():
    async def run():
        reader = InMemoryMetricReader()
        provider = MeterProvider(metric_readers=[reader])
        metrics = ClientMetrics(provider.get_meter("test"), include_unit_id=True,
                                connection_tracking=True)
        pdu_calls, connection_calls, packet_calls = [], [], []

        def trace_pdu(sending, pdu):
            pdu_calls.append(sending)
            return pdu

        def trace_packet(sending, data):
            packet_calls.append(sending)
            return data

        server = await asyncio.start_server(peer, "127.0.0.1", 0)
        async with server:
            client = AsyncModbusTcpClient(
                "127.0.0.1", port=server.sockets[0].getsockname()[1],
                timeout=2, retries=1, reconnect_delay=0,
                trace_packet=trace_packet,
                **metrics.hooks(trace_pdu=trace_pdu, trace_connect=connection_calls.append),
            )
            try:
                assert await client.connect()
                assert (await client.read_holding_registers(0, count=1, device_id=1)).registers == [230]
                error = await client.read_holding_registers(10, count=1, device_id=1)
                assert error.isError() and error.exception_code == 2
                assert (await client.read_holding_registers(20, count=1, device_id=1)).registers == [230]
                # Use a separate client for the deliberately unanswered read.
                timeout_metrics = ClientMetrics(provider.get_meter("test"), include_unit_id=True)
                timeout_client = AsyncModbusTcpClient(
                    "127.0.0.1", port=server.sockets[0].getsockname()[1],
                    timeout=0.2, retries=1, reconnect_delay=0,
                    **timeout_metrics.hooks(trace_pdu=trace_pdu),
                )
                try:
                    assert await timeout_client.connect()
                    with pytest.raises(ModbusIOException):
                        await asyncio.wait_for(
                            timeout_client.read_holding_registers(30, count=1, device_id=1),
                            timeout=2.5,
                        )
                finally:
                    timeout_client.close()
                assert sum(p.value for p in points(reader, "modbus.client.pdu.sent")) == 6
                assert sum(p.value for p in points(reader, "modbus.client.pdu.received")) == 3
                pt, = points(reader, "modbus.client.exception.responses")
                assert pt.value == 1
                assert dict(pt.attributes) == {"modbus.function_code": 3, "modbus.unit_id": 1,
                                               "modbus.exception_code": 2}
                assert pdu_calls.count(True) == 6 and pdu_calls.count(False) == 3
                assert packet_calls and True in connection_calls
                assert points(reader, "modbus.client.connections.observed")[0].value == 1
            finally:
                client.close()
                metrics.mark_disconnected()
                assert points(reader, "modbus.client.connections.observed")[0].value == 0
                provider.shutdown()
    asyncio.run(run())


def test_sync_real_tcp():
    async def run():
        reader = InMemoryMetricReader()
        provider = MeterProvider(metric_readers=[reader])
        metrics = ClientMetrics(provider.get_meter("test"))
        connections = []
        server = await asyncio.start_server(peer, "127.0.0.1", 0)
        async with server:
            def request():
                client = ModbusTcpClient(
                    "127.0.0.1", port=server.sockets[0].getsockname()[1], timeout=1,
                    **metrics.hooks(trace_connect=connections.append),
                )
                try:
                    assert client.connect()
                    assert client.read_holding_registers(0, count=1, device_id=1).registers == [230]
                finally:
                    client.close()
            try:
                await asyncio.to_thread(request)
                assert points(reader, "modbus.client.pdu.sent")[0].value == 1
                assert points(reader, "modbus.client.pdu.received")[0].value == 1
                # Sync TCP clients do not emit trace_connect in PyModbus 3.16.x.
                assert connections == []
                assert points(reader, "modbus.client.connections.observed") == []
            finally:
                provider.shutdown()
    asyncio.run(run())
