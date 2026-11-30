"""Write the optional lab admin configuration as a Compose env-file entry."""

import json
import sys
from pathlib import Path


BASE_PATH = "/corgi"
CALLBACK = f"https://lab-masa.nanshan.com.tw{BASE_PATH}/v1/admin/session/oidc/callback"


def render(path):
    try:
        raw = path.read_text(encoding="utf-8")
    except FileNotFoundError:
        return
    except (OSError, UnicodeError):
        raise SystemExit("Could not read secrets/admin-config.json as UTF-8.") from None

    try:
        config = json.loads(raw)
        if not isinstance(config, dict):
            raise ValueError
        encoded = json.dumps(config, separators=(",", ":"), allow_nan=False)
    except (ValueError, RecursionError):
        raise SystemExit("secrets/admin-config.json must contain one JSON object.") from None

    if config.get("base_path") not in (None, "", BASE_PATH, BASE_PATH + "/"):
        raise SystemExit("Lab admin base_path must be /corgi when set.")
    oidc = config.get("oidc")
    if oidc is not None and (not isinstance(oidc, dict) or oidc.get("redirect_url") != CALLBACK):
        raise SystemExit(f"Lab OIDC redirect_url must be {CALLBACK}.")

    # Keep dotenv quotes and Compose interpolation out of the JSON string values.
    literal = encoded.replace("'", r"\u0027").replace("$", r"\u0024")
    print(f"GATEWAY_ADMIN_CONFIG='{literal}'")


if __name__ == "__main__":
    render(Path(sys.argv[1]))
