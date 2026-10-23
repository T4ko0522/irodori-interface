"""Exercise reference preparation without downloading or running model weights."""

import wave
from types import SimpleNamespace

import pytest

from irodori_worker.runtime import Inference

torch = pytest.importorskip("torch")
sf = pytest.importorskip("soundfile")
upstream = pytest.importorskip("irodori_tts.inference_runtime")


class ReferenceCodec:
    sample_rate = 8000
    model = SimpleNamespace(
        hop_length=8000, encoder=torch.nn.Conv1d(1, 1, 1, stride=8000)
    )

    @staticmethod
    def _normalize_loudness(waveform, **kwargs):
        return waveform

    def encode_waveform(self, waveform, **kwargs):
        # One latent step per second keeps the fixture small and duration exact.
        return torch.ones((1, waveform.shape[-1] // 8000, 1))


class ReferenceRuntime(upstream.InferenceRuntime):
    def __init__(self):
        self.model = torch.nn.Linear(1, 1)
        self.model_cfg = SimpleNamespace(
            use_speaker_condition_resolved=True,
            latent_dim=1,
            latent_patch_size=1,
        )
        self.model_device = torch.device("cpu")
        self.codec = ReferenceCodec()
        self.default_max_ref_seconds = 30
        self.default_text_max_len = 256
        self.tokenizer = SimpleNamespace(encode=lambda text: torch.zeros(len(text) + 1))

    def synthesize(self, request):
        self.sampling_request = request
        latent, _ = self._load_reference_latent(req=request, batch_size=1, messages=[])
        # Expose the reference steps that reached the model boundary as frames.
        return SimpleNamespace(audio=latent.reshape(-1), sample_rate=8000)


def test_synthesis_uses_all_reference_latents_beyond_120_seconds(tmp_path):
    inference = Inference.__new__(Inference)
    inference.runtime = ReferenceRuntime()
    inference.cache = tmp_path / "cache"
    inference.cache.mkdir()
    inference.device = "cpu"
    reference = tmp_path / "reference.wav"
    with wave.open(str(reference), "wb") as audio:
        audio.setparams((1, 2, 8000, 0, "NONE", "not compressed"))
        audio.writeframes(b"\0\0" * (31 * 8000))
    output = tmp_path / "output.wav"

    result = inference.synthesize(
        dict(
            text="こんにちは",
            caption="自然な声",
            model="small-mf",
            steps=8,
            max_seconds=120,
            seed=42,
            references=[str(reference)] * 4,
            output_path=str(output),
        )
    )

    assert result == {"sample_rate": 8000, "frames": 124}
    assert sf.info(output).frames == 124
    assert inference.runtime.sampling_request.max_seconds == 120
    assert inference.runtime.sampling_request.num_steps == 8
