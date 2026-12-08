# Configuration

One YAML file, `config.yaml` by default. Every option, with comments, is in
[config.example.yaml](https://github.com/miguelangel-nubla/homeassistant-barcode-scanner/blob/main/config.example.yaml):

```yaml
--8<-- "config.example.yaml"
```

## `esphome`

The bridge listens and Home Assistant connects to it, as with any ESPHome device. Connections without
the key are refused. Make a key with `openssl rand -base64 32`, and give it in `encryption_key` or in
a file named by `encryption_key_file`.

The default port is 6056 and not ESPHome's usual 6053, so that the bridge can share a machine with
another ESPHome device, such as a voice assistant.

## `scanners`

A map: each key is the ID of a scanner, which is the `scanner` of its
[scan events](home-assistant.md#scan-events). `identification` takes the vendor and product IDs that
`--list-devices` shows, and a `serial` when several scanners share them.

`protocol` is how the scanner talks over USB. The options of one protocol go in a section named like it.

| Protocol | For | Options |
|---|---|---|
| `keyboard` (default) | Any scanner that types as a keyboard | `keyboard.layout`: `us` (default) or `es`. `keyboard.termination_char`: `enter`, `tab` or `none` |
| `snapi` | Symbol/Zebra scanners in SNAPI mode | None. Allows `feedback_timeout`, see [Scan feedback](home-assistant.md#scan-feedback-symbolzebra-scanners-in-snapi-mode) |

Before 1.2 the keyboard options were `keyboard_layout` and `termination_char` in the scanner itself,
which still works. Layouts are the files in
[pkg/layouts](https://github.com/miguelangel-nubla/homeassistant-barcode-scanner/tree/main/pkg/layouts).

## `homeassistant`

`instance_id` names the bridge in Home Assistant, the hostname by default. Home Assistant knows the
device by it: changing it makes a new device. Set it to run several bridges on one machine.

## `logging`

`level` is `debug`, `info`, `warn` or `error`, also set with `--log-level`. `format` is `text` or `json`.
