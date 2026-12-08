# Home Assistant

## Adding the bridge

Home Assistant finds the bridge by itself: accept it in **Settings > Devices & services** and enter the
`esphome.encryption_key` of the [configuration](configuration.md). If it is not found (Docker without host
networking, another network), add an **ESPHome** device by hand with the address of the machine and port 6056.

The bridge is one ESPHome device named after `instance_id`, with one device under it for each scanner.

## Scan Events

Every scan fires the event `esphome.barcode_scan` on Home Assistant's event bus:

| Data | |
|---|---|
| `scanner` | The scanner's ID in the config |
| `barcode` | What was scanned |
| `scan_id` | The time of the scan in milliseconds |
| `device_id` | The bridge's device in Home Assistant |

All of them are strings. One event per scan, also when the same code is scanned twice. A scan made while Home Assistant is not connected is dropped, not delivered late.

```yaml
automation:
  - alias: Barcode scanned
    mode: queued
    triggers:
      - trigger: event
        event_type: esphome.barcode_scan
        event_data:
          scanner: warehouse_scanner
    actions:
      - action: notify.persistent_notification
        data:
          message: "{{ trigger.event.data.barcode }}"
```

## Scan Event Entities

ESPHome event entities cannot carry a barcode, so the bridge has none. Where an entity is needed (dashboards, other programs reading Home Assistant), make one of the event with a template in `configuration.yaml`:

```yaml
template:
  - triggers:
      - trigger: event
        event_type: esphome.barcode_scan
        event_data:
          scanner: warehouse_scanner
    event:
      - name: Warehouse scanner
        unique_id: warehouse_scanner_scan
        event_type: scan
        event_types: "{{ ['scan'] }}"
        icon: mdi:barcode-scan
        attributes:
          scan: "{{ trigger.event.data }}"
```

The entity's `scan` attribute is the event's data, so the barcode is `scan.barcode`: in a template, `state_attr('event.warehouse_scanner', 'scan').barcode`.

## Keeping the Barcode a String

Home Assistant gives a type to the result of every template. A barcode rendered by itself, `"{{ trigger.event.data.barcode }}"`, stops being the string that was scanned when it looks like something else:

| Scanned | Becomes |
|---|---|
| `8410076472946` | The number 8410076472946 |
| A code of 19 or more digits | A number Home Assistant cannot store: the entity's state or the event is not delivered |
| `12.50` | 12.5 |
| ` 123 ` | 123 |
| `None`, `True`, `1,2`, `{"a": 1}` | Nothing, true, a list, a dictionary |

A code with letters or one that starts with a zero stays as it is. Inside a dictionary a string keeps its type, so pass the barcode in one:

- In an entity, the whole event as one attribute, as above. Not `barcode: "{{ trigger.event.data.barcode }}"`.
- In an action, the data as one template:

```yaml
actions:
  - action: script.handle_barcode
    data: "{{ {'barcode': trigger.event.data.barcode} }}"
```

Text around the code (`"Scanned {{ trigger.event.data.barcode }}"`) is always a string.

## Scan Feedback (Symbol/Zebra scanners in SNAPI mode)

A scanner with `protocol: snapi` and a `feedback_timeout` beeps the result of each scan:

| Sound | Meaning |
|---|---|
| Low-high, two tones | Home Assistant answered `ok` |
| Two long low beeps | Home Assistant answered `error` |
| Slow warble | Offline: Home Assistant is not connected, or no answer within `feedback_timeout` |

The scanner's own beep when it reads a barcode is a setting of the scanner and stays as it is.
Automations answer with the scanner's action, `esphome.{instance_id}_{scanner_id}_feedback` (in lower case, with `_` for anything but letters
and digits), giving
it `ok` or `error` and the `scan_id` of the event. `scan_id` is the time of the scan in
milliseconds, so a scan that arrives after the offline sound can be dropped instead of being done
twice:

```yaml
triggers:
  - trigger: event
    event_type: esphome.barcode_scan
    event_data:
      scanner: kitchen_scanner
conditions:
  # Late by more than an hour is a wrong clock, not a late scan.
  - "{{ not 6 < now().timestamp() - trigger.event.data.scan_id | int / 1000 < 3600 }}"
actions:
  - action: esphome.workstation_kitchen_scanner_feedback
    data:
      result: ok
      scan_id: "{{ trigger.event.data.scan_id }}"
```

Tested with a DS9208. Switch the scanner to SNAPI with Zebra's tools or the barcode in its manual.

## Connected sensor

A diagnostic binary sensor on each scanner's device, `binary_sensor.{scanner name}_connected`: whether the scanner is plugged in. It is unavailable while the bridge is not running.
