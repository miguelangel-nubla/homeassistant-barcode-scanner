"""End-to-end test: Home Assistant's own ESPHome client against the bridge.

It does what Home Assistant does when it connects to a device, then a scan and
its feedback. Run it with `make e2e`.
"""

import asyncio
import subprocess
import sys
import urllib.request
from pathlib import Path

from aioesphomeapi import (
    APIClient,
    BinarySensorInfo,
    InvalidEncryptionKeyAPIError,
    RequiresEncryptionAPIError,
)

ROOT = Path(__file__).resolve().parents[2]
PORT = 16053
KEY = "WlpaWlpaWlpaWlpaWlpaWlpaWlpaWlpaWlpaWlpaWlo="  # the harness's: 32 times "Z"
WRONG_KEY = "A" * 43 + "="


def control(path: str) -> str:
    """Do something on the harness, as a scanner would over USB."""
    with urllib.request.urlopen(f"http://127.0.0.1:16080{path}", timeout=5) as reply:
        return reply.read().decode().strip()


async def wait_for(what: str, condition) -> None:
    for _ in range(50):
        if condition():
            return
        await asyncio.sleep(0.1)
    raise AssertionError(f"timed out waiting for {what}")


async def refused(key: str | None, error: type[Exception]) -> None:
    client = APIClient("127.0.0.1", PORT, None, noise_psk=key)
    try:
        await client.connect(login=True)
    except error:
        return
    raise AssertionError(f"connected with key {key!r}")


async def run() -> None:
    await refused(None, RequiresEncryptionAPIError)
    await refused(WRONG_KEY, InvalidEncryptionKeyAPIError)

    client = APIClient("127.0.0.1", PORT, None, noise_psk=KEY)
    await client.connect(login=True)

    info = await client.device_info()
    assert info.name == "bridge-e2e" and info.friendly_name == "Barcode Bridge e2e", info
    assert sorted(device.name for device in info.devices) == ["Gun A", "Gun B"], info.devices
    # Home Assistant gives up on a device that does not answer this.
    await client.device_capabilities()

    entities, services = await client.list_entities_services()
    assert all(isinstance(entity, BinarySensorInfo) for entity in entities), entities
    assert sorted(entity.object_id for entity in entities) == ["gun_a_connected", "gun_b_connected"]
    assert {entity.device_id for entity in entities} == {device.device_id for device in info.devices}
    # Only gun A has feedback.
    assert [service.name for service in services] == ["gun_a_feedback"], services
    assert [arg.name for arg in services[0].args] == ["result", "scan_id"]

    states: dict[int, bool] = {}
    events: list = []
    client.subscribe_states(lambda state: states.__setitem__(state.key, state.state))
    client.subscribe_home_assistant_states_and_services(
        on_state=lambda *_: None,
        on_service_call=events.append,
        on_state_sub=lambda *_: None,
        on_state_request=lambda *_: None,
    )
    gun_a = next(entity.key for entity in entities if entity.object_id == "gun_a_connected")
    await wait_for("the first states", lambda: len(states) == 2)
    assert not any(states.values()), states

    assert control("/connected?scanner=gun_a&on=1") == "<nil>"
    await wait_for("gun A connected", lambda: states[gun_a])

    assert control("/scan?scanner=gun_a&barcode=0012345") == "<nil>"
    await wait_for("the scan", lambda: events)
    assert events[0].service == "esphome.barcode_scan" and events[0].is_event, events
    assert dict(events[0].data) == {"scanner": "gun_a", "barcode": "0012345", "scan_id": "42"}

    await client.execute_service(services[0], {"result": "ok", "scan_id": "42"})
    await wait_for("the feedback", lambda: control("/feedback") == "gun_a ok 42")

    await client.disconnect()
    # A scan with nobody to take it is refused, not kept.
    await wait_for("the scan to be refused", lambda: control("/scan?scanner=gun_a&barcode=1") != "<nil>")


def main() -> int:
    binary = ROOT / "dist" / "e2e-harness"
    subprocess.run(["go", "build", "-o", binary, "./tests/e2e/harness"], cwd=ROOT, check=True)
    harness = subprocess.Popen([binary], stderr=subprocess.PIPE, text=True)
    try:
        for _ in range(50):
            try:
                control("/feedback")
                break
            except OSError:
                asyncio.run(asyncio.sleep(0.1))
        asyncio.run(run())
    except BaseException:
        harness.terminate()
        sys.stderr.write(harness.communicate()[0])
        raise
    harness.terminate()
    print("e2e: ok")
    return 0


if __name__ == "__main__":
    sys.exit(main())
