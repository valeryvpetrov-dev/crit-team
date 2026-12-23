"""One protocol v1 request per process. Run the installed copy in isolated Python."""
import json
from pathlib import Path
import runpy
import sys


class PluginError(Exception):
    """A short public error code suitable for Inbox."""


def main():
    request = json.load(sys.stdin)
    response = {"version": 1, "id": request["id"]}
    try:
        if request["version"] != 1:
            raise PluginError("unsupported_version")
        entry = Path(__file__).with_name("plugin.py")
        handlers = runpy.run_path(str(entry), init_globals={"PluginError": PluginError})
        handler = handlers["OPERATIONS"].get(request["operation"])
        if handler is None:
            raise PluginError("unsupported_operation")
        response["data"] = handler(request["data"], Path(sys.argv[1]), *sys.argv[2:])
    except Exception as error:
        code = str(error) if isinstance(error, PluginError) else "plugin_failed"
        response["error"] = {"code": code, "message": "Could not complete the request."}
    print(json.dumps(response, ensure_ascii=False))


if __name__ == "__main__":
    main()
