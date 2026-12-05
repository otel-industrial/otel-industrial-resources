#!/usr/bin/env python3
"""BACnet/IP interop test peer built on BACpypes3. Device instance 1234."""
import asyncio
import json
import signal
import sys

from bacpypes3.app import Application
from bacpypes3.argparse import SimpleArgumentParser
from bacpypes3.basetypes import EngineeringUnits, StatusFlags
from bacpypes3.local.analog import AnalogInputObject, AnalogValueObject
from bacpypes3.local.binary import BinaryInputObject, BinaryValueObject
from bacpypes3.local.multistate import (
    MultiStateInputObject,
    MultiStateValueObject,
)


def build_objects():
    return [
        AnalogInputObject(
            objectIdentifier=("analog-input", 1),
            objectName="AI1",
            presentValue=-7.5,
            units=EngineeringUnits.degreesCelsius,
            statusFlags=StatusFlags([0, 0, 0, 1]),
            outOfService=True,
        ),
        AnalogValueObject(
            objectIdentifier=("analog-value", 1),
            objectName="AV1",
            presentValue=42.25,
            units=EngineeringUnits.percent,
            statusFlags=StatusFlags([0, 0, 0, 0]),
        ),
        BinaryInputObject(
            objectIdentifier=("binary-input", 1),
            objectName="BI1",
            presentValue="active",
            statusFlags=StatusFlags([0, 0, 0, 0]),
        ),
        BinaryValueObject(
            objectIdentifier=("binary-value", 1),
            objectName="BV1",
            presentValue="inactive",
            statusFlags=StatusFlags([0, 0, 0, 0]),
        ),
        MultiStateInputObject(
            objectIdentifier=("multi-state-input", 1),
            objectName="MSI1",
            presentValue=2,
            numberOfStates=3,
            statusFlags=StatusFlags([0, 0, 0, 0]),
        ),
        MultiStateValueObject(
            objectIdentifier=("multi-state-value", 1),
            objectName="MSV1",
            presentValue=3,
            numberOfStates=3,
            statusFlags=StatusFlags([0, 0, 0, 0]),
        ),
    ]


async def main():
    parser = SimpleArgumentParser()
    args = parser.parse_args(
        ["--name", "bacpypes3-peer", "--instance", "1234",
         "--address", "0.0.0.0:47808"] + sys.argv[1:]
    )
    app = Application.from_args(args)
    for obj in build_objects():
        app.add_object(obj)
    # The UDP endpoint is created by a background task. Announce readiness
    # only once every link layer has a bound local transport.
    for _ in range(100):
        if app.link_layers and all(
            getattr(getattr(ll, "server", None), "local_transport", None) is not None
            for ll in app.link_layers.values()
        ):
            break
        await asyncio.sleep(0.1)
    else:
        sys.exit("UDP endpoint did not bind")
    print(json.dumps({"event": "ready", "peer": "bacpypes3"}, separators=(",", ":")), flush=True)
    stop = asyncio.Event()
    loop = asyncio.get_running_loop()
    for sig in (signal.SIGTERM, signal.SIGINT):
        loop.add_signal_handler(sig, stop.set)
    await stop.wait()
    app.close()


if __name__ == "__main__":
    asyncio.run(main())
