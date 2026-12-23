"""Explicit, client-side PyModbus metric hooks (experimental)."""
from collections.abc import Callable
from threading import Lock
from typing import Any

from opentelemetry.metrics import Meter, get_meter

from .version import __version__


class ClientMetrics:
    """Create one instance per client; share a meter across clients.

    Opt in to connection tracking only for clients with lifecycle callbacks.
    Call mark_disconnected() after an explicit client close.
    """

    def __init__(self, meter: Meter | None = None, *, include_unit_id: bool = False,
                 connection_tracking: bool = False):
        meter = meter if meter is not None else get_meter(__name__, __version__)
        self._sent = meter.create_counter("modbus.client.pdu.sent", unit="{pdu}")
        self._received = meter.create_counter("modbus.client.pdu.received", unit="{pdu}")
        self._exceptions = meter.create_counter(
            "modbus.client.exception.responses", unit="{response}"
        )
        self._events = meter.create_counter(
            "modbus.client.connection.events", unit="{event}"
        ) if connection_tracking else None
        self._connections = meter.create_up_down_counter(
            "modbus.client.connections.observed", unit="{connection}"
        ) if connection_tracking else None
        self._include_unit_id = include_unit_id
        self._connected = False
        self._lock = Lock()

    def _observe_pdu(self, sending: bool, pdu: Any) -> None:
        try:
            fc = pdu.function_code
            if type(fc) is not int or not 0 <= fc <= 255:
                return
            exception = not sending and bool(fc & 0x80)
            attrs = {"modbus.function_code": fc & 0x7f if exception else fc}
            if self._include_unit_id:
                unit = getattr(pdu, "dev_id", None)
                if type(unit) is int and 0 <= unit <= 255:
                    attrs["modbus.unit_id"] = unit
            (self._sent if sending else self._received).add(1, attributes=attrs)
            if exception:
                code = getattr(pdu, "exception_code", None)
                if type(code) is int and 0 <= code <= 255:
                    self._exceptions.add(1, attributes={**attrs, "modbus.exception_code": code})
        except Exception:
            # Do not interfere with the application or expose protocol payloads.
            return

    def _observe_connection(self, connected: bool, *, callback: bool) -> None:
        if self._connections is None or type(connected) is not bool:
            return
        with self._lock:
            if callback and self._events is not None:
                try:
                    self._events.add(1, attributes={"modbus.connected": connected})
                except Exception:
                    pass
            if self._connected != connected:
                try:
                    self._connections.add(1 if connected else -1)
                except Exception:
                    return
                self._connected = connected

    def mark_disconnected(self) -> None:
        """Reset observed state after explicit close; not a callback event."""
        self._observe_connection(False, callback=False)

    def hooks(self, *, trace_pdu: Callable[[bool, Any], Any] | None = None,
              trace_connect: Callable[[bool], None] | None = None) -> dict[str, Any]:
        """Return constructor kwargs; leave the application's trace_packet unchanged."""
        def pdu_hook(sending: bool, pdu: Any) -> Any:
            if not sending:
                self._observe_pdu(False, pdu)
            result = trace_pdu(sending, pdu) if trace_pdu is not None else pdu
            if sending:
                self._observe_pdu(True, result)
            return result

        def connect_hook(connected: bool) -> None:
            self._observe_connection(connected, callback=True)
            if trace_connect is not None:
                trace_connect(connected)

        return {"trace_pdu": pdu_hook, "trace_connect": connect_hook}
