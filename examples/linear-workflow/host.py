"""Advance one published workflow. Keep credentials on the host."""
import argparse
import json
import os
import re
import sys
import time
import urllib.request
from urllib.parse import urlsplit


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def request(path, body=None):
    base = os.environ["GATEWAY_URL"].rstrip("/")
    url = urlsplit(base)
    if url.scheme != "https" and not (
        url.scheme == "http" and url.hostname in {"localhost", "127.0.0.1", "::1"}
    ):
        raise ValueError("Use HTTPS or a loopback Gateway")
    project = os.environ["GATEWAY_PROJECT"]
    if url.query or url.fragment or not re.fullmatch(r"[a-z0-9][a-z0-9_-]{2,62}", project):
        raise ValueError("Check Gateway base URL and project ID or slug")
    headers = {
        "Authorization": "Bearer " + os.environ["GATEWAY_TOKEN"],
        "Content-Type": "application/json",
    }
    payload = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(base + f"/v1/projects/{project}/linear-runs" + path, payload, headers)
    # Never forward the bearer token to a redirect target.
    with urllib.request.build_opener(NoRedirect()).open(req, timeout=30) as response:
        return json.load(response)


def advance(run, call=request, sleep=time.sleep):
    path = "/" + run["run_id"]
    while run["status"] in {"ready", "running"}:
        if run["status"] == "ready":
            run = call(path + "/dispatch", {"node_id": run["node_id"]})
        else:
            sleep(2)
            run = call(path)
    return run


def main():
    parser = argparse.ArgumentParser()
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("start", help="read the start request from stdin")
    for name in ("resume", "cancel", "report"):
        command = commands.add_parser(name)
        command.add_argument("run_id")
    args = parser.parse_args()
    if args.command == "start":
        run = request("", json.load(sys.stdin))
    else:
        if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._:-]{0,127}", args.run_id):
            parser.error("invalid run_id")
        path = "/" + args.run_id
        if args.command == "cancel":
            run = request(path + "/cancel", {})
        elif args.command == "report":
            run = request(path + "/reports", json.load(sys.stdin))
        else:
            run = request(path)
    print(run["run_id"], file=sys.stderr, flush=True)
    if args.command in {"start", "resume"}:
        run = advance(run)
    print(json.dumps(run, ensure_ascii=False))


if __name__ == "__main__":
    main()
