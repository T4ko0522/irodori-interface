"""Reference preparation retains the codec time axis across bounded windows."""

from types import SimpleNamespace

import pytest

from irodori_worker.runtime import Inference

torch = pytest.importorskip("torch")
sf = pytest.importorskip("soundfile")
codec_module = pytest.importorskip("irodori_tts.codec")


@pytest.mark.parametrize("seconds", [29, 30, 31, 61])
def test_long_reference_matches_full_codec_including_window_boundaries(
    tmp_path, seconds
):
    # A finite convolution models the upstream codec's local receptive field.
    conv = torch.nn.Conv1d(1, 2, 9, stride=4, padding=3)
    with torch.no_grad():
        conv.weight.fill_(0.125)
        conv.bias.zero_()
    model = SimpleNamespace(
        encoder=conv,
        quantizer=SimpleNamespace(in_proj=torch.nn.Identity()),
        _pad=lambda wav: torch.nn.functional.pad(wav, (0, -wav.shape[-1] % 4)),
        hop_length=4,
    )
    codec = codec_module.DACVAECodec(
        model=model,
        sample_rate=8000,
        latent_dim=1,
        device=torch.device("cpu"),
        dtype=torch.float32,
        deterministic_encode=True,
        deterministic_decode=True,
        normalize_db=-16,
    )
    # Non-hop-aligned tail, non-native rate, and stereo all exercise preprocessing.
    generator = torch.Generator().manual_seed(9)
    samples = torch.rand((seconds * 11025 + 3, 2), generator=generator) * 0.5 - 0.25
    reference = tmp_path / "reference.wav"
    sf.write(reference, samples.numpy(), 11025, subtype="PCM_16")
    data, rate = sf.read(reference, dtype="float32", always_2d=True)
    expected = codec.encode_waveform(torch.from_numpy(data.T.copy()).unsqueeze(0), rate)

    def bounded_input(module, args):
        if args[0].shape[-1] > 30 * 8000 + 32:
            raise NotImplementedError("long device convolution")

    conv.register_forward_pre_hook(bounded_input)
    inference = Inference.__new__(Inference)
    inference.runtime = SimpleNamespace(codec=codec)
    inference.cache = tmp_path / "cache"
    inference.cache.mkdir()
    inference.device = "cpu"
    [cached] = inference.features({"model": "small-mf", "references": [str(reference)]})
    actual = torch.load(cached, weights_only=True)

    assert actual.shape == expected.squeeze(0).shape
    torch.testing.assert_close(actual, expected.squeeze(0), rtol=1e-5, atol=1e-6)
