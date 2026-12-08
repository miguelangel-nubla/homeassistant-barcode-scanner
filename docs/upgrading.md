# Upgrading

## From 1.x to 2.0

Version 2.0 replaces MQTT with the ESPHome connection:

1. In the config, remove the `mqtt` section and `homeassistant.discovery_prefix`, and add `esphome.encryption_key`.
2. Add the bridge to Home Assistant, see [Home Assistant](home-assistant.md#adding-the-bridge).
3. Change automations from the `event.{instance_id}_{scanner_id}` entities to the `esphome.barcode_scan` event, or make the entities again with a template, see [Scan event entities](home-assistant.md#scan-event-entities). Answer scans with the feedback action instead of the notify entity.
4. Delete the old device from the MQTT integration. The diagnostics sensor is gone: use the connected sensors.

## From 0.x to 1.0

Version 1.0 removed the sensors with the last barcode and the health sensors, for scan events and the
connected sensor.
