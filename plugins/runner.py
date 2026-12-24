"""One protocol v1 request per process. Run the installed copy in isolated Python."""
import json
import os
from pathlib import Path
import runpy
import secrets
import selectors
import signal
import subprocess
import sys
import tempfile
import time


class PluginError(Exception):
    """A short public error code suitable for Inbox."""


def call_provider(executable, operation, data, timeout=50):
    """Run a trusted provider with a bounded response and no shell or repository imports."""
    if not os.path.isabs(executable):
        raise PluginError("invalid_executable")
    request_id = secrets.token_hex(16)
    request = {"version": 1, "id": request_id, "operation": operation, "data": data}
    env = {k: os.environ[k] for k in ("PATH", "HOME", "LANG", "TMPDIR") if k in os.environ}
    limit = 8 << 20
    output = bytearray()
    with tempfile.TemporaryDirectory() as work, tempfile.TemporaryFile() as source:
        source.write(json.dumps(request, ensure_ascii=False).encode("utf-8"))
        source.seek(0)
        process = subprocess.Popen([executable], stdin=source, stdout=subprocess.PIPE,
                                   stderr=subprocess.DEVNULL, env=env, cwd=work, start_new_session=True)
        try:
            deadline = time.monotonic() + timeout
            with selectors.DefaultSelector() as selector:
                selector.register(process.stdout, selectors.EVENT_READ)
                while True:
                    remaining = deadline - time.monotonic()
                    if remaining <= 0 or not selector.select(remaining):
                        raise PluginError("provider_timeout")
                    chunk = os.read(process.stdout.fileno(), 65536)
                    if not chunk:
                        break
                    if len(output) + len(chunk) > limit:
                        raise PluginError("provider_too_large")
                    output.extend(chunk)
                if process.wait(timeout=max(0, deadline - time.monotonic())):
                    raise PluginError("provider_failed")
        except subprocess.TimeoutExpired:
            raise PluginError("provider_timeout") from None
        finally:
            # Go interrupts the runner on cancellation. Also stop descendants
            # that kept stdout open after the provider itself exited.
            try:
                os.killpg(process.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            process.stdout.close()
            process.wait()
    response = json.loads(output)
    if (response.get("version") != 1 or response.get("id") != request_id
            or "error" in response or not isinstance(response.get("data"), dict)):
        raise PluginError("invalid_provider_response")
    return response["data"]


def main():
    request = json.load(sys.stdin)
    response = {"version": 1, "id": request["id"]}
    try:
        if request["version"] != 1:
            raise PluginError("unsupported_version")
        entry = Path(__file__).with_name("plugin.py")
        handlers = runpy.run_path(str(entry), init_globals={"PluginError": PluginError, "call_provider": call_provider})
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
