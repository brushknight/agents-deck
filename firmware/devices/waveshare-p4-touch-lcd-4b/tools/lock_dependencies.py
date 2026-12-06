"""Rebuild the exact components whose headers ship with the Arduino SDK.

Hybrid compilation copies rebuilt archives into the SDK but retains its
component headers. Resolving newer esp_wifi_remote/esp_hosted versions can
therefore mix incompatible Wi-Fi structures and libraries. Use the lockfile
from the pinned SDK, including on subsequent clean framework rebuilds.
The project manifest also pins the two wireless components: the resolver
otherwise updates esp_hosted even when seeded with the SDK lockfile.
"""
from pathlib import Path

Import("env")  # noqa: F821 (SCons)

platform = env.PioPlatform()  # noqa: F821
sdk = platform.get_package_dir("framework-arduinoespressif32-libs")
source = Path(sdk) / "esp32p4" / "dependencies.lock"
destination = Path(env.subst("$PROJECT_DIR")) / "dependencies.lock"  # noqa: F821
if not source.is_file():
    raise RuntimeError("The pinned Arduino P4 SDK is missing its component lockfile")
locked = source.read_bytes()
if not destination.is_file() or destination.read_bytes() != locked:
    destination.write_bytes(locked)
