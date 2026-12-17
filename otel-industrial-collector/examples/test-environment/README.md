# Test environment

A small, runnable demo of the OpenTelemetry Industrial Collector with all
four industrial protocols: simulated devices are polled by (Modbus,
EtherNet/IP) or publish to (Sparkplug) the `otelcol-industrial-gateway`
distribution, and an OPC UA test server sends it log records over a
subscription. Metrics land in Prometheus, logs in Loki, and both on one
Grafana dashboard. No hardware needed, and data shows up within a minute.

This is the first step of the shareable test environment in
[#27](https://github.com/otel-industrial/otel-industrial-resources/issues/27).

```mermaid
flowchart LR
  modbus["Modbus TCP simulator<br/>modbus-sim:5020"] --> gw
  enip["EtherNet/IP simulator<br/>enip-sim:44818"] --> gw
  spb["Sparkplug edge node simulator<br/>sparkplug-sim"] -- MQTT --> gw
  opcua["OPC UA test server<br/>opcua-sim:4840"] -- log events --> gw
  gw["otelcol-industrial-gateway<br/>modbus + ethernetip + sparkplug + opcua receivers<br/>(MQTT broker on :1883)"] -- "OTLP/HTTP metrics" --> prom["Prometheus<br/>:9090"]
  gw -- "OTLP/HTTP logs" --> loki["Loki<br/>:3100"]
  prom --> graf["Grafana<br/>:3000"]
  loki --> graf
```

## Run it

You need Docker or Podman, and network access for the first build. It
downloads Go modules and compiles the collector, and builds the OPC UA test
server (C#, from the
[OPC UA receiver's repository](https://github.com/bruegth/opentelemetry-collector-opcua-receiver/tree/91d3129184f0439fb1a744e41096e68b1bc37392/testserver),
at the same commit as the OCB manifests) with the .NET SDK image. Expect
several minutes the first time; later runs use the cache.

With a compose tool, from this directory:

```sh
docker compose up --build        # or: podman compose up --build
```

With plain Podman:

```sh
bash run-podman.sh               # start
bash run-podman.sh down          # stop and remove
```

Then open:

- Grafana: <http://localhost:3000>. The "OpenTelemetry Industrial Demo"
  dashboard opens as the home page; no login needed to view it.
- Prometheus: <http://localhost:9090>

Both ports are bound to `localhost` only. The simulators, the MQTT broker,
the OPC UA server and Loki are only reachable inside the demo network.

## What you should see

![The OpenTelemetry Industrial Demo dashboard: four device tiles, the availability timeline, Modbus, EtherNet/IP and Sparkplug charts, and OPC UA logs](dashboard.png)

*The red gap on the timeline is the Modbus simulator stopped for a minute and
started again, as described in [Try it](#try-it-take-a-device-offline).*

- **Device status:** `modbus.device.up` and `ethernetip.device.up` show UP, and
  so does the Sparkplug device. Sparkplug devices push data, so there is
  no `device.up` metric for them: the tile uses the receiver's `staleness`
  metric (seconds since the device last sent data) and shows UP while it is
  under 15 seconds. The OPC UA receiver is logs-only, so the OPC UA tile
  shows UP while log records from the server reach Loki (any in the last
  60 seconds).
- **Modbus registers and coils:** temperature, pressure, humidity, flow rate,
  pump and valve status from the Modbus simulator. The simulated pump
  switches on and off from time to time; the valve stays open.
- **EtherNet/IP tags:** temperature as a line and the pump status as ON/OFF.
- **Sparkplug:** motor speed, motor temperature and a parts counter from a
  simulated conveyor (`demo-group` / `demo-node` / `demo-conveyor`). The
  simulator sends DDATA every 5 seconds; the receiver reports the latest
  values every 30 seconds, so these lines move in 30-second steps.
- **OPC UA logs:** one log record every 5 seconds from the test server's
  `ServerLog` object (OPC UA Part 26), with severity, in the logs panel at the
  bottom.
- **Scrape errors:** close to zero while the polled devices are up.

## Try it: take a device offline

Stop the Modbus simulator and watch the dashboard:

```sh
docker compose stop modbus-sim      # Podman: podman stop otel-industrial-demo-modbus-sim
docker compose start modbus-sim     # Podman: podman start otel-industrial-demo-modbus-sim
```

Within a poll or two, the Modbus device turns DOWN and scrape errors rise for
the `modbus` receiver. After you start it again, it comes back UP after the
reconnect backoff (set short in `collector.yaml` for the demo; the default
grows to 60 s). See
[Device availability alerts](../../../docs/otel-industrial-environments/security/device-availability.md)
for alert examples.

The same works for the Sparkplug simulator. It publishes instead of being
polled, so its tile turns DOWN at the receiver's next report after it goes
silent (within about 45 seconds), and UP again at the first report after it
reconnects. Keep it stopped for a minute or more to see it:

```sh
docker compose stop sparkplug-sim   # Podman: podman stop otel-industrial-demo-sparkplug-sim
docker compose start sparkplug-sim  # Podman: podman start otel-industrial-demo-sparkplug-sim
```

For OPC UA, stop the test server for a minute or more. The logs stop, the tile
turns DOWN once no log record arrived in the last 60 seconds, and after you
start it again the receiver re-subscribes on its own:

```sh
docker compose stop opcua-sim       # Podman: podman stop otel-industrial-demo-opcua-sim
docker compose start opcua-sim      # Podman: podman start otel-industrial-demo-opcua-sim
```

## Files

| File | What it does |
|---|---|
| `Dockerfile` | Builds `otelcol-industrial-gateway` from this checkout (`make LOCAL=1`) and the Modbus, EtherNet/IP and Sparkplug simulators. The OPC UA test server is built from the receiver's own repository |
| [`../../receiver/mqttsparkplugreceiver/cmd/simulator`](../../receiver/mqttsparkplugreceiver/cmd/simulator) | Sparkplug edge node simulator, built in the Dockerfile from the receiver's module |
| `compose.yaml` | Simulators, OPC UA test server, gateway, Prometheus, Loki and Grafana |
| `run-podman.sh` | The same setup with plain Podman |
| `collector.yaml` | Receivers, processors, and the OTLP export of metrics to Prometheus and logs to Loki |
| `prometheus.yaml` | OTLP ingestion settings: promotes resource attributes to labels, accepts slightly late points |
| `grafana/` | Prometheus and Loki data sources, dashboard provider and the dashboard |

## Notes and limitations

- The gateway image is built from your checkout, so the demo reflects your
  branch, not a release.
- Metric names in Prometheus follow its OTLP translation, for example
  `modbus.device.up` becomes `modbus_device_up`, with a unit suffix in some
  setups. The dashboard queries match both forms.
- The OPC UA receiver is alpha and logs-only. The demo uses its
  subscription mode (`collection_mode: subscription`): the test server's
  `GetRecords` method returns fixed records from 2025, which Loki rejects as
  too old. The receiver also stops the whole collector at startup if the
  server isn't reachable, and port 4840 opens before the server is ready. So
  `run-podman.sh` starts the gateway only after the server logs that startup
  has finished, and `compose.yaml` waits 5 s more after the port opens.
- The Sparkplug receiver runs the MQTT broker itself. Port 1883 is only
  reachable inside the demo network. At startup it logs one harmless
  `unexpected topic: STATE/demo-gateway` error for its own status message
  ([#39](https://github.com/otel-industrial/otel-industrial-resources/issues/39)).
- For local testing only. Don't point it at production equipment without
  reading the safety notes in
  [#27](https://github.com/otel-industrial/otel-industrial-resources/issues/27).
