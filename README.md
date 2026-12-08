<!-- --8<-- [start:main] -->
# Home Assistant Barcode Scanner Bridge

A lightweight Go application that bridges USB HID barcode scanners to Home Assistant. It shows up there as an ESPHome device: Home Assistant connects to it with its ESPHome integration, no MQTT broker needed, and every scan is an event in Home Assistant.

## Features

- **Multi-Scanner Support**: Configure and manage multiple barcode scanners simultaneously
- **USB HID Integration**: Direct USB HID communication with barcode scanners
- **International Keyboard Support**: Support for different keyboard layouts (US, Spanish, etc.)
- **Home Assistant Discovery**: Found by the ESPHome integration, encrypted connection
- **Flexible Configuration**: YAML-based configuration with scanner identification by VID/PID
- **Automatic Reconnection**: Handles scanner and Home Assistant disconnections
- **Cross-Platform**: Supports Linux, Windows, and macOS
- **Docker Support**: Ready-to-use Docker images available
- **Scan Feedback**: Symbol/Zebra scanners beep what Home Assistant did with each scan
- **Connection Monitoring**: A connected sensor per scanner

## Quick Start

### 1. Download and Install

Download the latest release for your platform from the [releases page](https://github.com/miguelangel-nubla/homeassistant-barcode-scanner/releases).

### 2. Identify Your Scanner

List available HID devices to find your barcode scanner:

```bash
homeassistant-barcode-scanner --list-devices
```

This will show available devices with their Vendor ID (VID) and Product ID (PID).

### 3. Create Configuration

Create a `config.yaml` file:

```yaml
# Connection from Home Assistant
esphome:
  encryption_key: "..." # openssl rand -base64 32

# Scanner configuration
scanners:
  warehouse_scanner:
    name: "Warehouse Scanner"
    identification:
      vendor_id: 0x60e # From --list-devices output
      product_id: 0x16c7 # From --list-devices output
    keyboard:
      layout: "us" # Keyboard layout: "us", "es", etc.
      termination_char: "enter"

# Home Assistant integration
homeassistant:
  instance_id: "workstation" # Optional, uses hostname if not set

# Logging
logging:
  level: "info"
  format: "text"
```

### 4. Run the Application

```bash
homeassistant-barcode-scanner --config config.yaml
```

### 5. Add It to Home Assistant

Home Assistant finds the bridge by itself: accept it in **Settings > Devices & services** and enter the encryption key.

Every scan now fires the event `esphome.barcode_scan` in Home Assistant.
<!-- --8<-- [end:main] -->

## Documentation

- [Installation](docs/installation.md): binary, Docker, from source, USB permissions
- [Configuration](docs/configuration.md): every option
- [Home Assistant](docs/home-assistant.md): scan events, event entities, scan feedback
- [Troubleshooting](docs/troubleshooting.md)
- [Upgrading](docs/upgrading.md) from 1.x
- [Development](docs/development.md): building, testing, architecture

## License

MIT, see [LICENSE](LICENSE). Bugs and ideas: [GitHub Issues](https://github.com/miguelangel-nubla/homeassistant-barcode-scanner/issues).
