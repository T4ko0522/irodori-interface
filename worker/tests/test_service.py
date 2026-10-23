import wave

import pytest

from irodori_worker.service import Service, WorkerError


class FakeInference:
    def validate(self, request):
        self.last_request = request
        if len(request["text"]) > 16:
            raise WorkerError("token_limit", "Token limit exceeded.", 422)
        return {"text_tokens": 3, "caption_tokens": 2}

    def synthesize(self, request):
        with wave.open(request["output_path"], "wb") as audio:
            audio.setparams((1, 2, 8000, 0, "NONE", "not compressed"))
            audio.writeframes(b"\0\0" * 8000)
        return {"sample_rate": 8000, "frames": 8000}


@pytest.fixture
def service_request(tmp_path):
    references = tmp_path / "references"
    references.mkdir()
    reference = references / "ref.wav"
    with wave.open(str(reference), "wb") as audio:
        audio.setparams((1, 2, 8000, 0, "NONE", "not compressed"))
        audio.writeframes(b"\0\0" * 8000)
    request = dict(
        text="こんにちは",
        caption="自然な声",
        model="small-mf",
        steps=8,
        max_seconds=30,
        seed=42,
        references=[str(reference)],
    )
    return Service(tmp_path, FakeInference()), request


def test_validate_reference_and_return_token_counts(service_request):
    service, request = service_request
    assert service.handle("/validate", request) == {
        "text_tokens": 3,
        "caption_tokens": 2,
    }


@pytest.mark.parametrize("frames,count", [(1, 1), (8000 * 31, 1), (8000 * 31, 4)])
def test_accepts_nonempty_references_without_duration_limits(
    service_request, frames, count
):
    service, request = service_request
    with wave.open(request["references"][0], "wb") as audio:
        audio.setparams((1, 2, 8000, 0, "NONE", "not compressed"))
        audio.writeframes(b"\0\0" * frames)
    request["references"] *= count
    assert service.handle("/validate", request) == {
        "text_tokens": 3,
        "caption_tokens": 2,
    }


def test_rejects_empty_reference_audio(service_request):
    service, request = service_request
    with wave.open(request["references"][0], "wb") as audio:
        audio.setparams((1, 2, 8000, 0, "NONE", "not compressed"))
    with pytest.raises(WorkerError, match="Invalid reference audio"):
        service.handle("/validate", request)


def test_reject_reference_outside_data(service_request, tmp_path):
    service, request = service_request
    request["references"] = [str(tmp_path / "secret.wav")]
    with pytest.raises(WorkerError, match="Invalid reference"):
        service.handle("/validate", request)


def test_reject_reference_symlink_escape(service_request, tmp_path):
    service, request = service_request
    outside = tmp_path / "outside.wav"
    outside.write_bytes(b"private")
    link = tmp_path / "references" / "link.wav"
    link.symlink_to(outside)
    request["references"] = [str(link)]
    with pytest.raises(WorkerError, match="Invalid reference"):
        service.handle("/validate", request)


@pytest.mark.parametrize(
    "updates",
    [
        {"model": "small", "steps": 8},
        {"steps": True},
        {"seed": True},
        {"references": []},
        {"references": ["relative.wav"]},
        {"text": " "},
    ],
)
def test_reject_invalid_requests(service_request, updates):
    service, request = service_request
    request.update(updates)
    with pytest.raises(WorkerError):
        service.handle("/validate", request)


def test_reject_truncated_audio(service_request):
    service, request = service_request
    from pathlib import Path

    path = Path(request["references"][0])
    path.write_bytes(path.read_bytes()[:100])
    with pytest.raises(WorkerError, match="Invalid reference audio"):
        service.handle("/validate", request)


def test_synthesize_writes_audio_only_inside_audio_dir(service_request, tmp_path):
    service, request = service_request
    request["output_path"] = str(tmp_path / "audio" / "out.wav")
    assert service.handle("/synthesize", request) == {
        "sample_rate": 8000,
        "frames": 8000,
    }
    with wave.open(request["output_path"], "rb") as audio:
        assert audio.getnframes() == 8000
    request["output_path"] = str(tmp_path / "references" / "out.wav")
    with pytest.raises(WorkerError, match="Invalid output"):
        service.handle("/synthesize", request)


def test_token_overflow_does_not_produce_output(service_request, tmp_path):
    service, request = service_request
    request.update(text="あ" * 17, output_path=str(tmp_path / "audio" / "out.wav"))
    with pytest.raises(WorkerError, match="Token limit"):
        service.handle("/synthesize", request)
    assert not (tmp_path / "audio" / "out.wav").exists()


def test_empty_text_is_a_semantic_input_error(service_request):
    service, request = service_request
    request["text"] = " \n\t "
    with pytest.raises(WorkerError) as error:
        service.handle("/validate", request)
    assert error.value.status == 422
    assert error.value.code == "invalid_request"


@pytest.mark.parametrize("seconds", [1, 120])
def test_max_seconds_reaches_inference(service_request, seconds):
    service, request = service_request
    request["max_seconds"] = seconds
    service.handle("/validate", request)
    assert service.inference.last_request["max_seconds"] == seconds


@pytest.mark.parametrize("seconds", [0, -1, 121, 1.5, True, "30", None])
def test_reject_invalid_max_seconds(service_request, seconds):
    service, request = service_request
    request["max_seconds"] = seconds
    with pytest.raises(WorkerError, match="Invalid max_seconds"):
        service.handle("/validate", request)
