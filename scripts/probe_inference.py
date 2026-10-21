#!/usr/bin/env python3
"""Run pinned, offline Irodori smoke measurements with synthetic reference audio."""

from __future__ import annotations

import argparse
import gc
import importlib.metadata
import json
import math
import os
import platform
import resource
import subprocess
import sys
import time
from datetime import datetime, timezone
from pathlib import Path

UPSTREAM_REVISION = "89f9d8fbd4d51ea019867ee1197725ede1df13c5"
REVISIONS = {
    "small": (
        "Aratako/Irodori-TTS-v4.1-Small",
        "2b28324dc263ed5e6638b3cf3dd94c82ead07b4b",
    ),
    "small-mf": (
        "Aratako/Irodori-TTS-v4.1-Small-MF",
        "ccc78f5d480b6e51b69b2d5042a14c4da04fea6e",
    ),
    "watermark": (
        "sony/silentcipher",
        "a1c4d021905e0dc5b24be5f68db5fc4dba410ee1",
    ),
    "codec": (
        "Aratako/Semantic-DACVAE-Japanese-32dim",
        "47376ee24834d7a05a48ebabfe3cde29b3c5e214",
    ),
}
TEXT = "こんにちは。今日は穏やかな一日です。"
CAPTION = "落ち着いた自然な声で、はっきりと話す。"


def summarize_audio(samples, sample_rate: int) -> dict:
    """Validate decoded mono samples and return JSON-safe waveform facts."""
    if sample_rate <= 0:
        raise ValueError("sample rate must be positive")
    count, peak = 0, 0.0
    for value in samples:
        value = float(value)
        if not math.isfinite(value):
            raise ValueError("audio contains nonfinite samples")
        count += 1
        peak = max(peak, abs(value))
    if not count:
        raise ValueError("audio is empty")
    return {
        "sample_count": count,
        "sample_rate": sample_rate,
        "duration_seconds": count / sample_rate,
        "peak_absolute": peak,
        "finite": True,
    }


def write_report(path: Path, report: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = path.with_suffix(".tmp")
    temporary.write_text(
        json.dumps(report, indent=2, ensure_ascii=False, allow_nan=False) + "\n"
    )
    temporary.replace(path)


def snapshot_path(cache: Path, name: str) -> Path:
    repo, revision = REVISIONS[name]
    path = cache / ("models--" + repo.replace("/", "--")) / "snapshots" / revision
    if not path.is_dir():
        raise FileNotFoundError(f"pinned cached snapshot missing: {path}")
    return path


def memory(torch) -> dict:
    rss_kib = int(
        subprocess.check_output(
            ["ps", "-o", "rss=", "-p", str(os.getpid())], text=True
        ).strip()
    )
    # Darwin reports ru_maxrss in bytes; Linux reports KiB.
    peak = resource.getrusage(resource.RUSAGE_SELF).ru_maxrss
    return {
        "rss_bytes": rss_kib * 1024,
        "process_peak_rss_bytes": peak if sys.platform == "darwin" else peak * 1024,
        "mps_allocated_bytes": torch.mps.current_allocated_memory(),
        "mps_driver_allocated_bytes": torch.mps.driver_allocated_memory(),
    }


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--upstream", type=Path, required=True)
    parser.add_argument(
        "--cache", type=Path, default=Path.home() / ".cache/huggingface/hub"
    )
    parser.add_argument("--output", type=Path, default=Path("data/probe"))
    parser.add_argument("--codec-device", choices=["mps", "cpu"], default="mps")
    args = parser.parse_args()
    args.upstream = args.upstream.expanduser().resolve()
    args.output = args.output.expanduser().resolve()
    args.output.mkdir(parents=True, exist_ok=True)
    revision = subprocess.check_output(
        ["git", "-C", str(args.upstream), "rev-parse", "HEAD"], text=True
    ).strip()
    if revision != UPSTREAM_REVISION:
        parser.error(f"upstream HEAD must be {UPSTREAM_REVISION}, got {revision}")
    paths = {name: snapshot_path(args.cache.expanduser(), name) for name in REVISIONS}
    # Upstream SilentCipher resolves main internally; fail if its offline ref drifted.
    watermark_ref = paths["watermark"].parent.parent / "refs" / "main"
    if watermark_ref.read_text().strip() != REVISIONS["watermark"][1]:
        parser.error("cached SilentCipher main differs from pinned watermark revision")
    os.environ["HF_HUB_CACHE"] = str(args.cache.expanduser().resolve())
    os.environ["HF_HUB_OFFLINE"] = "1"
    os.environ["TRANSFORMERS_OFFLINE"] = "1"
    sys.path.insert(0, str(args.upstream))
    import soundfile as sf
    import torch
    from irodori_tts.inference_runtime import (
        InferenceRuntime,
        RuntimeKey,
        SamplingRequest,
        save_wav,
    )

    if not torch.backends.mps.is_available():
        parser.error("MPS is unavailable")
    packages = {}
    for name in (
        "torch",
        "torchaudio",
        "torchcodec",
        "transformers",
        "dacvae",
        "silentcipher",
        "huggingface-hub",
        "soundfile",
    ):
        dist = importlib.metadata.distribution(name)
        packages[name] = {
            "version": dist.version,
            "direct_url": json.loads(dist.read_text("direct_url.json") or "null"),
        }
    report = {
        "started_at": datetime.now(timezone.utc).isoformat(),
        "platform": platform.platform(),
        "python": sys.version,
        "machine": platform.machine(),
        "upstream_revision": revision,
        "upstream_status": subprocess.check_output(
            ["git", "-C", str(args.upstream), "status", "--short"], text=True
        ),
        "snapshots": {
            name: {
                "repo": REVISIONS[name][0],
                "revision": REVISIONS[name][1],
                "path": str(path),
            }
            for name, path in paths.items()
        },
        "packages": packages,
        "model_device": "mps",
        "codec_device": args.codec_device,
        "precision": "fp32",
        "seed": 42,
        "text": TEXT,
        "caption": CAPTION,
        "runtime_policy": "unload before loading another model",
        "runs": [],
        "loads": [],
    }
    report_path = args.output / "report.json"
    runtime = None
    current_model = None
    try:
        for model, steps, no_ref in [
            ("small", 40, True),
            ("small", 40, False),
            ("small-mf", 4, False),
            ("small-mf", 8, False),
            ("small-mf", 16, False),
        ]:
            if model != current_model:
                if runtime is not None:
                    runtime.unload()
                    del runtime
                    runtime = None
                    gc.collect()
                    torch.mps.empty_cache()
                before = memory(torch)
                started = time.perf_counter()
                runtime = InferenceRuntime.from_key(
                    RuntimeKey(
                        checkpoint=str(paths[model] / "model.safetensors"),
                        model_device="mps",
                        codec_device=args.codec_device,
                        codec_repo=str(paths["codec"] / "weights.pth"),
                    )
                )
                torch.mps.synchronize()
                report["loads"].append(
                    {
                        "model": model,
                        "seconds": time.perf_counter() - started,
                        "before": before,
                        "after": memory(torch),
                    }
                )
                current_model = model
                write_report(report_path, report)
            name = "synthetic-reference" if no_ref else f"{model}-{steps}"
            run = {
                "name": name,
                "model": model,
                "steps": steps,
                "no_ref": no_ref,
                "before": memory(torch),
            }
            report["runs"].append(run)
            write_report(report_path, report)
            print(f"[probe] {name}", flush=True)
            started = time.perf_counter()
            result = runtime.synthesize(
                SamplingRequest(
                    text=TEXT,
                    caption=CAPTION,
                    no_ref=no_ref,
                    seed=42,
                    num_steps=steps,
                    ref_wav=None
                    if no_ref
                    else str(args.output / "synthetic-reference.wav"),
                )
            )
            torch.mps.synchronize()
            run["synthesis_seconds"] = time.perf_counter() - started
            run["after"] = memory(torch)
            run["audio"] = summarize_audio(
                result.audio.flatten().tolist(), result.sample_rate
            )
            path = save_wav(
                args.output / f"{name}.wav", result.audio, result.sample_rate
            )
            decoded, sample_rate = sf.read(path, dtype="float32", always_2d=True)
            if decoded.shape[1] != 1:
                raise ValueError("probe expects mono WAV")
            run["wav"] = summarize_audio(decoded[:, 0], sample_rate)
            run["wav_path"] = str(path)
            run["wav_bytes"] = path.stat().st_size
            run["stage_seconds"] = dict(result.stage_timings)
            run["messages"] = result.messages
            run["status"] = "passed"
            del result
            write_report(report_path, report)
            print(json.dumps(run, ensure_ascii=False), flush=True)
    except Exception as exc:
        report["error"] = {"type": type(exc).__name__, "message": str(exc)}
        write_report(report_path, report)
        raise
    finally:
        if runtime is not None:
            runtime.unload()
    report["completed_at"] = datetime.now(timezone.utc).isoformat()
    write_report(report_path, report)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
