# Installation

## Binary

1. Download the binary for your platform from the [releases](https://github.com/miguelangel-nubla/homeassistant-barcode-scanner/releases)
2. Make it executable (Linux/macOS): `chmod +x homeassistant-barcode-scanner`
3. Run it with your [configuration](configuration.md): `homeassistant-barcode-scanner --config config.yaml`

```text
--config, -c FILE    Load configuration from FILE (default: config.yaml)
--list-devices       List available HID devices for configuration
--log-level LEVEL    Set log level: debug, info, warn, error (default: info)
--version, -v        Show version
```

### Device permissions (Linux)

Without root, reading a scanner needs a udev rule, in `/etc/udev/rules.d/99-barcode-scanner.rules`
with the IDs of your scanner:

```text
SUBSYSTEM=="hidraw", ATTRS{idVendor}=="060e", ATTRS{idProduct}=="16c7", MODE="0666", GROUP="plugdev"
```

Then `sudo udevadm control --reload-rules && sudo udevadm trigger`.

## Docker

[compose.yaml](https://github.com/miguelangel-nubla/homeassistant-barcode-scanner/blob/main/compose.yaml):

```yaml
--8<-- "compose.yaml"
```

- **`privileged: true`** is needed: the HID library enumerates USB devices and opens them at a low
  level, and neither device mounts (`devices:`), capabilities (`cap_add:`) nor mounting `/dev` and
  `/sys` were enough in tests. A privileged container has full access to the host's devices: keep the
  image up to date and the machine on a network you trust.
- **`network_mode: host`** lets Home Assistant find the bridge by mDNS. Without it publish port 6056,
  set `esphome.mdns: false` and add the device to Home Assistant by address.
- **If the host runs avahi**, also mount its D-Bus socket
  (`/run/dbus/system_bus_socket:/run/dbus/system_bus_socket:ro`): the bridge then announces itself
  through avahi. Otherwise it answers mDNS itself under the host's name, beside avahi, and avahi
  takes any difference between their addresses for a host name conflict and renames the host
  (`<host>-2.local`).

## From source

Go 1.26 or later, a C compiler and, on Linux, the libusb and hidapi development files
(`libusb-1.0-0-dev libhidapi-dev` on Debian):

```bash
git clone https://github.com/miguelangel-nubla/homeassistant-barcode-scanner.git
cd homeassistant-barcode-scanner
go build -o homeassistant-barcode-scanner
```
