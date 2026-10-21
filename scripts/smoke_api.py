"""Run a signed Go -> Unix worker -> MPS smoke test with temporary test keys."""

import argparse
import base64
import json
import os
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
import wave
from pathlib import Path


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", type=Path, default=Path("bin/irodori"))
    parser.add_argument("--models", type=Path, required=True)
    parser.add_argument("--reference", type=Path, required=True)
    parser.add_argument("--output", type=Path, default=Path("data/api-smoke"))
    args = parser.parse_args()
    binary = str(args.binary.resolve())
    args.output.mkdir(parents=True, exist_ok=True, mode=0o700)
    reference = base64.b64encode(args.reference.read_bytes()).decode()
    report = {"cases": [], "signed_api": True}
    with tempfile.TemporaryDirectory(prefix="irodori-", dir="/tmp") as temporary:
        root = Path(temporary)
        data = root / "data"
        private, public = root / "private.pem", root / "public.pem"

        def cli(*arguments, expected=0):
            result = subprocess.run(
                [binary, *map(str, arguments)], capture_output=True, check=False
            )
            if result.returncode != expected:
                raise RuntimeError(result.stderr.decode(errors="replace"))
            return result.stdout

        cli("keygen", "--private", private, "--public", public)
        for key in ("one", "two"):
            cli(
                "keys",
                "add",
                "--data-dir",
                data,
                "--id",
                key,
                "--name",
                key,
                "--public",
                public,
            )
        with socket.socket() as listener:
            listener.bind(("127.0.0.1", 0))
            port = listener.getsockname()[1]
        authority = f"127.0.0.1:{port}"
        base = f"http://{authority}"
        sock = root / "worker.sock"
        processes = []
        with (root / "worker.log").open("wb") as worker_log:
            processes.append(
                subprocess.Popen(
                    [
                        sys.executable,
                        "-m",
                        "irodori_worker",
                        "--socket",
                        str(sock),
                        "--data-dir",
                        str(data),
                        "--models",
                        str(args.models.resolve()),
                    ],
                    stdout=worker_log,
                    stderr=worker_log,
                )
            )
            try:
                deadline = time.monotonic() + 30
                while not sock.exists():
                    if time.monotonic() > deadline or processes[0].poll() is not None:
                        raise RuntimeError("Worker startup failed.")
                    time.sleep(0.1)
                with (root / "api.log").open("wb") as api_log:
                    processes.append(
                        subprocess.Popen(
                            [
                                binary,
                                "serve",
                                "--data-dir",
                                str(data),
                                "--socket",
                                str(sock),
                                "--listen",
                                authority,
                                "--authority",
                                authority,
                            ],
                            stdout=api_log,
                            stderr=api_log,
                        )
                    )
                    deadline = time.monotonic() + 30
                    while True:
                        try:
                            urllib.request.urlopen(base + "/characters", timeout=1)
                        except urllib.error.HTTPError as error:
                            assert error.code == 401, error.code
                            break
                        except urllib.error.URLError:
                            if time.monotonic() > deadline:
                                raise RuntimeError("API startup failed.") from None
                            time.sleep(0.1)
                        else:
                            raise RuntimeError("Unauthenticated request accepted.")

                    def request(
                        path,
                        method="GET",
                        body=None,
                        idem=None,
                        key="one",
                        expected=0,
                        output=None,
                    ):
                        command = [
                            "request",
                            "--url",
                            base + path,
                            "--private",
                            private,
                            "--key-id",
                            key,
                            "--method",
                            method,
                        ]
                        if body is not None:
                            body_file = root / "body.json"
                            body_file.write_text(json.dumps(body, ensure_ascii=False))
                            command += ["--body", body_file]
                        if idem:
                            command += ["--idempotency-key", idem]
                        if output:
                            command += ["--output", output]
                        raw = cli(*command, expected=expected)
                        return json.loads(raw) if raw else None

                    character = request(
                        "/characters",
                        "POST",
                        {
                            "name": "Smoke",
                            "caption": "落ち着いた自然な声。",
                            "references": [{"wav_base64": reference}],
                        },
                    )
                    shared = request("/characters", key="two")
                    assert shared[0]["id"] == character["id"]
                    cases = [
                        ("default-mf8", {}),
                        ("small40", {"model": "small"}),
                        ("mf4", {"steps": 4}),
                        ("mf16", {"steps": 16}),
                    ]
                    for label, options in cases:
                        payload = {
                            "text": "こんにちは。今日は穏やかな一日です。",
                            "character_id": character["id"],
                            "seed": 42,
                            **options,
                        }
                        start = time.monotonic()
                        job = request("/generations", "POST", payload, label)
                        replay = request("/generations", "POST", payload, label)
                        assert replay["id"] == job["id"]
                        conflict = request(
                            "/generations",
                            "POST",
                            {**payload, "text": "別の入力。"},
                            label,
                            expected=1,
                        )
                        assert conflict["code"] == "idempotency_conflict"
                        deadline = time.monotonic() + 330
                        while job["state"] in ("queued", "running"):
                            if time.monotonic() > deadline:
                                raise RuntimeError("Generation timed out.")
                            time.sleep(0.2)
                            job = request(job["status_url"], key="two")
                        assert job["state"] == "succeeded", job.get("error_code")
                        audio = args.output / f"{label}-{time.time_ns()}.wav"
                        request(job["audio_url"], output=audio, key="two")
                        with wave.open(str(audio), "rb") as wav:
                            assert wav.getframerate() == 48000 and wav.getnframes() > 0
                            frames = wav.getnframes()
                        report["cases"].append(
                            {
                                "case": label,
                                "model": job["model"],
                                "steps": job["steps"],
                                "frames": frames,
                                "sample_rate": 48000,
                                "accept_to_download_seconds": time.monotonic() - start,
                                "audio": str(audio),
                            }
                        )
                    listing = request("/generations?limit=2", key="two")
                    assert len(listing["items"]) == 2 and listing["next_cursor"]
                    cli("keys", "revoke", "--data-dir", data, "--id", "two")
                    assert (
                        request("/characters", key="two", expected=1)["code"]
                        == "unauthorized"
                    )
                    report["shared_keys_and_revocation"] = True
                    report["idempotency_replay_and_conflict"] = True
            finally:
                for process in reversed(processes):
                    process.terminate()
                for process in reversed(processes):
                    try:
                        process.wait(timeout=15)
                    except subprocess.TimeoutExpired:
                        process.kill()
                        process.wait()
    report["completed_unix"] = time.time()
    report_path = args.output / "report.json"
    report_path.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n")
    os.chmod(report_path, 0o600)
    print(report_path)


if __name__ == "__main__":
    main()
