import contextlib
import gc
import hashlib
import json
import logging
import os
from pathlib import Path
from typing import Any
from unittest.mock import patch

from .models import MODELS, UPSTREAM_REVISION
from .references import encode_reference
from .service import WorkerError
from .text_chunks import split_text


@contextlib.contextmanager
def quiet_dependencies():
    """Upstream may print user paths; expose only our sanitized errors."""
    previous = logging.root.manager.disable
    logging.disable(logging.CRITICAL)
    try:
        with open(os.devnull, "w") as sink:
            with contextlib.redirect_stdout(sink), contextlib.redirect_stderr(sink):
                yield
    finally:
        logging.disable(previous)


def check_imports():
    with quiet_dependencies():
        import dacvae  # noqa: F401
        import silentcipher  # noqa: F401
        import soundfile  # noqa: F401
        import torch  # noqa: F401
        from irodori_tts.inference_runtime import InferenceRuntime  # noqa: F401


def token_counts(runtime: Any, normalized_text: str, caption: str) -> dict[str, int]:
    """Count the exact untruncated upstream tokens, including its BOS token."""
    split_text(runtime.tokenizer, normalized_text, runtime.default_text_max_len)
    text_tokens = int(runtime.tokenizer.encode(normalized_text).numel())
    caption_tokens = (
        int(runtime.caption_tokenizer.encode(caption.strip()).numel())
        if runtime.caption_tokenizer is not None
        else 0
    )
    if caption_tokens > runtime.default_caption_max_len:
        raise WorkerError("caption_token_limit", "Caption token limit exceeded.", 422)
    return {"text_tokens": text_tokens, "caption_tokens": caption_tokens}


class Inference:
    def __init__(self, models: Path, data_dir: Path, device: str = "mps"):
        self.models = models
        self.cache = data_dir.resolve() / "cache"
        self.device = device
        self.runtime: Any = None
        self.loaded_model: str | None = None
        for name in MODELS:
            self.snapshot(name)

    def snapshot(self, name: str) -> Path:
        manifest = json.loads((self.models / "manifest.json").read_text())
        if manifest["upstream_revision"] != UPSTREAM_REVISION:
            raise ValueError("Upstream revision mismatch.")
        entry = manifest["models"][name]
        if any(entry[key] != value for key, value in MODELS[name].items()):
            raise ValueError("Model revision mismatch.")
        path = Path(entry["path"])
        if (
            not path.is_absolute()
            or path.name != entry["revision"]
            or not (path / entry["file"]).is_file()
        ):
            raise ValueError("Incomplete model snapshot.")
        return path

    def load(self, model: str):
        if self.loaded_model == model and self.runtime is not None:
            return self.runtime
        import torch

        self.runtime = None
        self.loaded_model = None
        gc.collect()
        if torch.backends.mps.is_available():
            torch.mps.empty_cache()
        # Disable hidden hub access from all transitive model loaders.
        os.environ["HF_HUB_OFFLINE"] = "1"
        os.environ["TRANSFORMERS_OFFLINE"] = "1"
        with quiet_dependencies():
            import silentcipher
            from irodori_tts.inference_runtime import InferenceRuntime, RuntimeKey

            watermark_dir = self.snapshot("watermark") / "44_1_khz/73999_iteration"
            original_loader = silentcipher.get_model

            def pinned_watermark(*, model_type, device):
                return original_loader(
                    model_type=model_type,
                    device=device,
                    ckpt_path=str(watermark_dir),
                    config_path=str(watermark_dir / "hparams.yaml"),
                )

            # Upstream has no watermark path parameter. Scope its public loader
            # override to construction so no mutable HF 'main' is consulted.
            with patch.object(silentcipher, "get_model", pinned_watermark):
                self.runtime = InferenceRuntime.from_key(
                    RuntimeKey(
                        checkpoint=str(self.snapshot(model) / MODELS[model]["file"]),
                        codec_repo=str(
                            self.snapshot("codec") / MODELS["codec"]["file"]
                        ),
                        model_device=self.device,
                        codec_device=self.device,
                    )
                )
        self.loaded_model = model
        return self.runtime

    def features(self, request: dict[str, Any]) -> list[str]:
        import soundfile as sf
        import torch

        runtime = self.runtime
        paths = []
        for reference in request["references"]:
            digest = hashlib.sha256()
            digest.update(UPSTREAM_REVISION.encode())
            digest.update(MODELS[request["model"]]["revision"].encode())
            digest.update(MODELS["codec"]["revision"].encode())
            digest.update(self.device.encode())
            digest.update(
                b"normalize=-16,ensure_max=True,fp32,deterministic-windowed-v2"
            )
            digest.update(Path(reference).read_bytes())
            target = self.cache / (digest.hexdigest() + ".pt")
            if target.is_symlink():
                raise ValueError("Invalid feature cache.")
            if not target.exists():
                data, rate = sf.read(reference, dtype="float32", always_2d=True)
                waveform = torch.from_numpy(data.T.copy()).unsqueeze(0)
                with quiet_dependencies(), torch.inference_mode():
                    latent = (
                        encode_reference(runtime.codec, waveform, rate).cpu().squeeze(0)
                    )
                if latent.shape[0] == 0:
                    raise WorkerError("invalid_audio", "Empty reference features.", 422)
                temporary = target.with_suffix(".tmp")
                torch.save(latent, temporary)
                temporary.chmod(0o600)
                temporary.replace(target)
            paths.append(str(target))
        return paths

    def validate(self, request: dict[str, Any]) -> dict[str, int]:
        with quiet_dependencies():
            runtime = self.load(request["model"])
            from irodori_tts.text_normalization import normalize_text

            normalized = normalize_text(request["text"]).strip()
            counts = token_counts(runtime, normalized, request["caption"])
            self.features(request)
        return counts

    def synthesize(self, request: dict[str, Any]) -> dict[str, int]:
        import numpy as np
        import soundfile as sf
        import torch
        from irodori_tts import inference_runtime as upstream
        from irodori_tts.text_normalization import normalize_text

        normalized = normalize_text(request["text"]).strip()
        chunks = split_text(
            self.runtime.tokenizer, normalized, self.runtime.default_text_max_len
        )
        waveforms = []
        frames = 0
        sample_rate = None
        with quiet_dependencies():
            references = self.features(request)
            for chunk in chunks:
                # The serial worker has normalized the full text before splitting.
                # The pinned upstream normalizer is not idempotent; bypass only
                # its second pass, restoring the module symbol even on failure.
                with patch.object(upstream, "normalize_text", lambda text: text):
                    result = self.runtime.synthesize(
                        upstream.SamplingRequest(
                            text=chunk,
                            caption=request["caption"],
                            ref_latents=references,
                            # Zero disables reference trimming.
                            max_ref_seconds=0,
                            num_steps=request["steps"],
                            max_seconds=request["max_seconds"],
                            seed=request["seed"],
                        )
                    )
                if result.audio.numel() == 0 or not torch.isfinite(result.audio).all():
                    raise WorkerError(
                        "inference_failed", "Invalid generated audio.", 500
                    )
                if (
                    not isinstance(result.sample_rate, int)
                    or result.sample_rate <= 0
                    or (sample_rate is not None and result.sample_rate != sample_rate)
                ):
                    raise WorkerError("inference_failed", "Invalid sample rate.", 500)
                sample_rate = result.sample_rate
                waveform = result.audio.detach().float().cpu().reshape(-1).numpy()
                frames += len(waveform)
                if frames > request["max_seconds"] * sample_rate:
                    raise WorkerError(
                        "audio_duration_limit",
                        "Generated audio exceeds the requested total duration limit.",
                        422,
                    )
                waveforms.append(waveform)
                del result
            assert sample_rate is not None  # split_text always returns nonempty chunks.
            waveform = np.concatenate(waveforms)
            path = request["output_path"]
            # Exclusive creation and no symlink following, including final write.
            fd = os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
            try:
                with os.fdopen(fd, "wb") as output:
                    sf.write(
                        output,
                        waveform,
                        sample_rate,
                        format="WAV",
                        subtype="PCM_16",
                    )
            except Exception:
                Path(path).unlink(missing_ok=True)
                raise
        return {"sample_rate": sample_rate, "frames": frames}
