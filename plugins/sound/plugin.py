"""Generate a short tone locally. The host supplies only the event kind."""
from array import array
import math
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import wave


def notify(event, data, volume="30", when="ready"):
    kind = event["kind"]
    if kind not in ("review.ready", "review.finished", "reviews.updated"):
        raise PluginError("unknown_event")
    if when not in ("ready", "finished", "all") or not 1 <= int(volume) <= 100:
        raise PluginError("invalid_sound_settings")
    finished = kind == "review.finished"
    if when != "all" and finished != (when == "finished"):
        return {}
    players = ("afplay",) if sys.platform == "darwin" else ("pw-play", "paplay", "aplay")
    player = next((path for name in players if (path := shutil.which(name)) and Path(path).is_absolute()), None)
    if not player:
        raise PluginError("no_audio_player")
    rate = 44100
    frequency = 440 if finished else 620
    amplitude = int(volume) * 160
    samples = array("h", (
        int(amplitude * min(1, i / 220) * math.exp(-24 * i / rate)
            * math.sin(2 * math.pi * frequency * i / rate)) for i in range(rate // 5)
    ))
    if sys.byteorder == "big":
        samples.byteswap()
    with tempfile.TemporaryDirectory(dir=data) as temp:
        path = str(Path(temp) / "tone.wav")
        with wave.open(path, "wb") as stream:
            stream.setparams((1, 2, rate, 0, "NONE", ""))
            stream.writeframes(samples.tobytes())
        try:
            subprocess.run([player, path], timeout=3, check=True, stdin=subprocess.DEVNULL,
                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        except (OSError, subprocess.SubprocessError):
            raise PluginError("audio_playback_failed")
    return {}


OPERATIONS = {"events.notify": notify}
