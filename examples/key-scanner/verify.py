"""Validate a Corgi v2 Workspace API Key candidate locally without echoing it."""

import argparse
import base64
import json
from pathlib import Path
import re
import sys
import zlib


PREFIXES = ("corgi_live_", "corgi_test_")
PATTERN = re.compile(r"^corgi_(?:live|test)_([A-Za-z0-9_-]{42}[AEIMQUYcgkosw048])_([0-9A-Za-z]{6})$")
ALPHABET = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"


def checksum(body):
    value = zlib.crc32(body.encode("ascii"))
    reversed_digits = []
    for _ in range(6):
        value, digit = divmod(value, len(ALPHABET))
        reversed_digits.append(ALPHABET[digit])
    return "".join(reversed(reversed_digits))


def valid_v2(candidate):
    match = PATTERN.fullmatch(candidate)
    if match is None:
        return False
    body, suffix = match.groups()
    return checksum(body) == suffix


def verify_fixture(path):
    fixture = json.loads(path.read_text(encoding="utf-8"))
    if fixture["alphabet"] != ALPHABET:
        raise ValueError("format rules differ from the fixture")
    vectors = fixture["vectors"]
    if not vectors:
        raise ValueError("missing vectors")
    for vector in vectors:
        raw = bytes.fromhex(vector["body_hex"])
        body = base64.urlsafe_b64encode(raw).decode("ascii").rstrip("=")
        for prefix in PREFIXES:
            candidate = prefix + body + "_" + vector["checksum"]
            replacement = "1" if candidate[-1] == "0" else "0"
            if not valid_v2(candidate) or valid_v2(candidate[:-1] + replacement) or valid_v2(prefix + body):
                raise ValueError("checksum vector failed")
    return len(vectors)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--fixture", type=Path, help="validate the split synthetic vectors in key-format.json")
    args = parser.parse_args()
    if args.fixture:
        try:
            count = verify_fixture(args.fixture)
        except (KeyError, OSError, TypeError, ValueError):
            print("Synthetic vector validation failed", file=sys.stderr)
            return 1
        print(f"Validated {count} synthetic vectors and rejected missing or modified checksums")
        return 0

    candidate = sys.stdin.read(64).removesuffix("\n").removesuffix("\r")
    valid = valid_v2(candidate)
    print("valid v2 format" if valid else "invalid v2 format")
    return 0 if valid else 1


if __name__ == "__main__":
    sys.exit(main())
