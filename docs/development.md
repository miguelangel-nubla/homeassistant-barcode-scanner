# Development

## Commands

| | |
|---|---|
| `go build` | Local build |
| `make test` | Unit tests, with the race detector |
| `make e2e` | End-to-end test: Home Assistant's ESPHome client library against the bridge (needs Python) |
| `golangci-lint run` | Lint, as CI does |
| `yamllint .` | Lint YAML, as CI does |
| `make proto` | Regenerate `pkg/esphome/pb/api.pb.go` (needs `protoc` and `protoc-gen-go`) |
| `make docs-serve` | This documentation on <http://localhost:8000> |
| `goreleaser --clean --snapshot --skip sign` | Release build |

A push to `main` releases: commits follow [Conventional Commits](https://www.conventionalcommits.org).

## Architecture

| Package | |
|---|---|
| `pkg/cli` | Command line, logging, lifecycle |
| `pkg/app` | Wires everything: `ServiceManager` starts and stops the services, `EventHandlers` takes scans to Home Assistant, `Feedback` plays their results |
| `pkg/config` | The YAML configuration and its validation |
| `pkg/scanner` | USB HID: finding scanners, reconnecting, one `Protocol` per kind of scanner (`keyboard`, `snapi`) |
| `pkg/layouts` | Keyboard layouts, embedded in the binary |
| `pkg/esphome` | The device side of the ESPHome native API: Noise handshake, framing, the few messages used, mDNS (through avahi over D-Bus where it runs, else its own responder) |
| `pkg/homeassistant` | What a scanner is in Home Assistant: a sub-device, a connected sensor, a feedback action, scan events |

A scan goes: `scanner` reads it from USB, `app.EventHandlers` gives it a scan ID and starts waiting for
feedback, `homeassistant.Integration` fires `esphome.barcode_scan` through `esphome.Server`. It is sent at
most once: with no Home Assistant connected it is dropped and the offline sound plays.

Entities are fixed at startup, from the configuration; Home Assistant lists them on every connection.
The device name and its made-up MAC address derive from `homeassistant.instance_id`.

## The ESPHome protocol

There is no Go library for the device side, so `pkg/esphome` implements it:

- `pb/api.proto` is the used part of ESPHome's `api.proto`, with the same names and field numbers. The
  ESPHome release it is from is `ProtocolVersion` in `server.go`.
- The API version in the hello (`apiVersionMinor`) is a promise: clients ask newer devices for more.
  Home Assistant gives up on a device of API 1.15 or later that does not answer
  `DeviceCapabilitiesRequest`. Before raising it, read what changed in ESPHome's `api.proto`.
- A message the server does not know is logged at debug level: with a client that keeps reconnecting,
  look there first.
- `make e2e` is the check that Home Assistant's client still accepts the bridge. To test against a new
  Home Assistant, raise `aioesphomeapi` in `tests/e2e/requirements.txt` to the version in its
  `homeassistant/components/esphome/manifest.json`.
