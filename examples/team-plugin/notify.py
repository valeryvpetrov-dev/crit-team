#!/usr/bin/env python3
"""Write a local JSON Lines log of ready and finished reviews."""
import json
import os
from pathlib import Path
import sys


def main():
    request = json.load(sys.stdin)
    response = {"version": 1, "id": request["id"]}
    if request["version"] != 1 or request["operation"] != "events.notify":
        response["error"] = {"code": "unsupported_request", "message": "Expected events.notify v1."}
    else:
        card = request["data"]["card"]
        event = {
            "event": request["data"]["kind"],
            "session": card["id"],
            "generation": card["generation"],
            "round": card["round"],
            "verdict": request["data"].get("verdict"),
        }
        try:
            fd = os.open(Path(sys.argv[1]), os.O_WRONLY | os.O_CREAT | os.O_APPEND, 0o600)
            with os.fdopen(fd, "a", encoding="utf-8") as log:
                if hasattr(os, "fchmod"):
                    os.fchmod(log.fileno(), 0o600)
                log.write(json.dumps(event) + "\n")
            response["data"] = {}
        except OSError:
            response["error"] = {"code": "log_unavailable", "message": "Could not write the event log."}
    print(json.dumps(response))


if __name__ == "__main__":
    main()
