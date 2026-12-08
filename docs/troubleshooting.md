# Troubleshooting

## Scanner Not Detected

1. Run `--list-devices` to verify the scanner is visible
2. Check USB permissions, see [Device permissions](installation.md#device-permissions-linux)
3. Verify VID/PID values in configuration
4. Try different USB ports or cables

## Home Assistant Does Not Find or Connect to the Bridge

1. Check that port 6056 (TCP) of the machine is reachable from Home Assistant
2. Discovery needs mDNS (UDP 5353) between both: otherwise add the ESPHome device by address
3. "Invalid encryption key" in Home Assistant: compare it with `esphome.encryption_key`
4. The bridge logs every client it refuses, and why

## Debug Logging

Enable debug logging for detailed troubleshooting:

```bash
homeassistant-barcode-scanner --log-level debug
```
