import http.client
import json
import multiprocessing
import socket
import stat
import time
import wave
from contextlib import closing

import pytest

from irodori_worker.server import serve
from irodori_worker.service import Service


class BrokenInference:
    def validate(self, request):
        if request["text"] == "fail":
            raise RuntimeError("secret text and /private/path")
        return {"text_tokens": 3, "caption_tokens": 2}


class UnixConnection(http.client.HTTPConnection):
    def __init__(self, path):
        super().__init__("localhost", timeout=3)
        self.path = path

    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX)
        self.sock.settimeout(self.timeout)
        self.sock.connect(str(self.path))


def run_server(path, data):
    serve(path, Service(data, BrokenInference()), read_timeout=0.2)


@pytest.fixture
def worker(tmp_path):
    # macOS AF_UNIX paths have a short limit; pytest's full temp path exceeds it.
    import tempfile
    from pathlib import Path

    with tempfile.TemporaryDirectory(prefix="iw-", dir="/tmp") as directory:
        path = Path(directory) / "worker.sock"
        context = multiprocessing.get_context("spawn")
        process = context.Process(target=run_server, args=(path, tmp_path))
        process.start()
        try:
            deadline = time.monotonic() + 10
            while not path.exists():
                if time.monotonic() >= deadline or not process.is_alive():
                    pytest.fail("Worker did not start")
                time.sleep(0.01)
            yield path
        finally:
            process.terminate()
            process.join(5)


def test_process_health_and_socket_permissions(worker):
    assert stat.S_IMODE(worker.stat().st_mode) == 0o600
    assert stat.S_IMODE(worker.parent.stat().st_mode) == 0o700
    with closing(UnixConnection(worker)) as connection:
        connection.request("GET", "/health")
        response = connection.getresponse()
        assert response.status == 200
        assert json.loads(response.read()) == {"ready": True}


def test_bad_json_returns_sanitized_error(worker):
    with closing(UnixConnection(worker)) as connection:
        connection.request("POST", "/validate", b'{"secret":')
        response = connection.getresponse()
        assert response.status == 400
        assert json.loads(response.read()) == {
            "code": "invalid_request",
            "message": "Invalid JSON.",
        }


@pytest.mark.parametrize(
    "text,status,expected",
    [
        ("こんにちは", 200, {"text_tokens": 3, "caption_tokens": 2}),
        ("fail", 500, {"code": "inference_failed", "message": "Inference failed."}),
    ],
)
def test_process_validation_boundary(worker, tmp_path, text, status, expected):
    path = tmp_path / "references" / "reference.wav"
    with wave.open(str(path), "wb") as audio:
        audio.setparams((1, 2, 8000, 0, "NONE", "not compressed"))
        audio.writeframes(b"\0\0" * 8000)
    body = dict(
        text=text,
        caption="自然",
        model="small",
        steps=40,
        max_seconds=30,
        seed=42,
        references=[str(path)],
    )
    with closing(UnixConnection(worker)) as connection:
        connection.request("POST", "/validate", json.dumps(body))
        response = connection.getresponse()
        assert response.status == status
        assert json.loads(response.read()) == expected


def test_slow_body_times_out(worker):
    with socket.socket(socket.AF_UNIX) as connection:
        connection.settimeout(3)
        connection.connect(str(worker))
        connection.sendall(b"POST /validate HTTP/1.0\r\nContent-Length: 10\r\n\r\n{")
        response = b""
        while packet := connection.recv(8192):
            response += packet
        assert b"408" in response
        assert b"request_timeout" in response


def test_startup_does_not_import_inference_dependencies():
    import subprocess
    import sys

    subprocess.run(
        [
            sys.executable,
            "-c",
            (
                "import sys; import irodori_worker.__main__; "
                "assert 'torch' not in sys.modules; "
                "assert 'irodori_tts' not in sys.modules"
            ),
        ],
        check=True,
    )
