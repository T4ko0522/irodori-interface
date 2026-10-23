import wave
from pathlib import Path
from typing import Any, Protocol

Request = dict[str, Any]


class InferenceBackend(Protocol):
    def validate(self, request: Request) -> dict[str, int]: ...

    def synthesize(self, request: Request) -> dict[str, int]: ...


class WorkerError(Exception):
    def __init__(self, code: str, message: str, status: int = 400):
        super().__init__(message)
        self.code = code
        self.message = message
        self.status = status


class Service:
    def __init__(self, data_dir: Path, inference: InferenceBackend):
        self.data_dir = Path(data_dir).resolve()
        self.inference = inference
        self.data_dir.mkdir(parents=True, exist_ok=True, mode=0o700)
        self.data_dir.chmod(0o700)
        for name in ("references", "audio", "cache"):
            directory = self.data_dir / name
            if directory.is_symlink():
                raise ValueError("Data directories must not be symlinks.")
            directory.mkdir(exist_ok=True, mode=0o700)
            directory.chmod(0o700)

    def path(self, value: Any, area: str, existing: bool = False) -> str:
        message = "Invalid reference path." if existing else "Invalid output path."
        if not isinstance(value, str) or not Path(value).is_absolute():
            raise WorkerError("invalid_request", message)
        candidate = Path(value)
        try:
            resolved = candidate.resolve(strict=existing)
            resolved.relative_to(self.data_dir / area)
            if candidate.is_symlink() or resolved.suffix.lower() != ".wav":
                raise ValueError()
            if existing and not resolved.is_file():
                raise ValueError()
            if not existing and (resolved.exists() or not resolved.parent.is_dir()):
                raise ValueError()
        except (OSError, ValueError, RuntimeError):
            raise WorkerError("invalid_request", message) from None
        return str(resolved)

    def handle(self, endpoint: str, request: Any) -> dict[str, int]:
        if endpoint not in ("/validate", "/synthesize"):
            raise WorkerError("not_found", "Unknown endpoint.", 404)
        if not isinstance(request, dict):
            raise WorkerError("invalid_request", "Expected a JSON object.")
        fields = {
            "text",
            "caption",
            "model",
            "steps",
            "max_seconds",
            "seed",
            "references",
        }
        if endpoint == "/synthesize":
            fields.add("output_path")
        if set(request) != fields:
            raise WorkerError("invalid_request", "Invalid request fields.")
        request = dict(request)
        if (
            not isinstance(request["text"], str)
            or not request["text"].strip()
            or not isinstance(request["caption"], str)
        ):
            raise WorkerError("invalid_request", "Invalid text or caption.", 422)
        model = request["model"]
        steps = request["steps"]
        if (
            model not in ("small", "small-mf")
            or type(steps) is not int
            or steps not in ((40,) if model == "small" else (4, 8, 16))
        ):
            raise WorkerError("invalid_request", "Invalid model or steps.")
        max_seconds = request["max_seconds"]
        if type(max_seconds) is not int or not 1 <= max_seconds <= 120:
            raise WorkerError("invalid_request", "Invalid max_seconds.")
        seed = request["seed"]
        if type(seed) is not int or not -(2**63) <= seed < 2**64:
            raise WorkerError("invalid_request", "Invalid seed.")
        references = request["references"]
        if not isinstance(references, list) or not 1 <= len(references) <= 4:
            raise WorkerError("invalid_request", "Expected 1 to 4 references.")
        request["references"] = [self.path(p, "references", True) for p in references]
        for reference in request["references"]:
            try:
                with wave.open(reference, "rb") as audio:
                    if (
                        audio.getnchannels() not in (1, 2)
                        or audio.getsampwidth() not in (2, 3, 4)
                        or not 8000 <= audio.getframerate() <= 96000
                        or audio.getnframes() == 0
                    ):
                        raise ValueError()
                    # Read the payload too: a forged header is not a valid clip.
                    size = (
                        audio.getnframes() * audio.getnchannels() * audio.getsampwidth()
                    )
                    if len(audio.readframes(audio.getnframes())) != size:
                        raise ValueError()
            except (OSError, EOFError, wave.Error, ValueError, ZeroDivisionError):
                raise WorkerError(
                    "invalid_audio", "Invalid reference audio.", 422
                ) from None
        if endpoint == "/synthesize":
            request["output_path"] = self.path(request["output_path"], "audio")
        try:
            counts = self.inference.validate(request)
            if endpoint == "/validate":
                return counts
            return self.inference.synthesize(request)
        except WorkerError:
            raise
        except Exception:
            raise WorkerError("inference_failed", "Inference failed.", 500) from None
