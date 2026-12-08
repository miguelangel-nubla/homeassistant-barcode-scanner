# CLAUDE.md

Bridge from USB HID barcode scanners to Home Assistant, which connects to it as to an ESPHome device.

- Commands, architecture and the ESPHome protocol notes: [docs/development.md](docs/development.md).
  Read it before changing `pkg/esphome`.
- User documentation is in `docs/`, one page per topic. A fact lives in one place: options in
  `config.example.yaml`, the Docker setup in `compose.yaml` (both are included in the pages), the intro
  and quick start in `README.md` (included in `docs/index.md`). Check with
  `mkdocs build --strict` (`make docs-build`).
- Run `make test` and `make e2e` before committing. CI also runs `golangci-lint` and `yamllint .`.
- A push to `main` releases, by Conventional Commits: do not push without being asked.
- Scans are delivered at most once, never stored or resent: do not add retries or queues.
