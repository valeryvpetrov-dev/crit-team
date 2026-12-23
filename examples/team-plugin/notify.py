#!/usr/bin/env python3
"""Write a local JSON Lines log of ready and finished reviews."""
import json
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
            "round": card["round"],
            "verdict": request["data"].get("verdict"),
        }
        try:
            with Path(sys.argv[1]).open("a", encoding="utf-8") as log:
                log.write(json.dumps(event) + "\n")
            response["data"] = {}
        except OSError:
            response["error"] = {"code": "log_unavailable", "message": "Could not write the event log."}
    print(json.dumps(response))


if __name__ == "__main__":
    main()
