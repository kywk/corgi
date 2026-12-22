#!/usr/bin/env python3
"""Print the checksum Flyway records for an SQL migration read from standard input."""
import sys
import zlib


def checksum(data: bytes) -> int:
    crc = 0
    # Flyway hashes the lines without their terminators and stores a signed 32-bit value.
    for line in data.decode('utf-8-sig').replace('\r\n', '\n').replace('\r', '\n').split('\n'):
        crc = zlib.crc32(line.encode(), crc)
    return crc - (1 << 32) if crc >= 1 << 31 else crc


if __name__ == '__main__':
    print(checksum(sys.stdin.buffer.read()))
