"""Model-free synthesis checks at the upstream runtime boundary."""

from types import SimpleNamespace

import pytest

from irodori_worker.runtime import Inference
from irodori_worker.service import WorkerError

torch = pytest.importorskip("torch")
sf = pytest.importorskip("soundfile")
pytest.importorskip("irodori_tts.inference_runtime")


class Tokenizer:
    def encode(self, text):
        return SimpleNamespace(numel=lambda: len(text) + 1)


class Runtime:
    tokenizer = Tokenizer()
    default_text_max_len = 5

    def __init__(self, outputs):
        self.outputs = iter(outputs)
        self.requests = []

    def synthesize(self, request):
        self.requests.append(request)
        audio, rate = next(self.outputs)
        return SimpleNamespace(audio=torch.tensor(audio), sample_rate=rate)


def prepare(tmp_path, outputs):
    inference = Inference.__new__(Inference)
    inference.runtime = Runtime(outputs)
    # Reference encoding is an external codec boundary; no weights are loaded.
    references = ["prepared-reference.pt"]
    feature_requests = []

    def features(request):
        feature_requests.append(request)
        return references

    inference.features = features
    request = dict(
        text="あいうえおか",
        caption="自然な声",
        model="small-mf",
        steps=16,
        max_seconds=2,
        seed=42,
        references=["reference.wav"],
        output_path=str(tmp_path / "output.wav"),
    )
    return inference, request, feature_requests, references


def test_chunked_audio_keeps_order_and_shared_generation_options(tmp_path):
    inference, request, features, references = prepare(
        tmp_path, [([0.1, 0.2], 4), ([0.3, 0.4], 4)]
    )
    assert inference.synthesize(request) == {"sample_rate": 4, "frames": 4}
    audio, rate = sf.read(request["output_path"])
    assert rate == 4
    assert audio.tolist() == pytest.approx([0.1, 0.2, 0.3, 0.4], abs=0.00004)
    assert len(features) == 1
    requests = inference.runtime.requests
    assert [r.text for r in requests] == ["あいうえ", "おか"]
    for item in requests:
        assert item.caption == request["caption"]
        assert item.seed == 42
        assert item.num_steps == 16
        assert item.max_seconds == 2
        assert item.ref_latents is references


@pytest.mark.parametrize(
    "outputs,code",
    [
        ([([0.1] * 5, 4), ([0.2] * 4, 4)], "audio_duration_limit"),
        ([([0.1], 4), ([0.2], 8)], "inference_failed"),
        ([([0.1], 4), ([], 4)], "inference_failed"),
        ([([0.1], 4), ([float("nan")], 4)], "inference_failed"),
    ],
)
def test_failed_combination_leaves_no_partial_wav(tmp_path, outputs, code):
    inference, request, _, _ = prepare(tmp_path, outputs)
    with pytest.raises(WorkerError) as error:
        inference.synthesize(request)
    assert error.value.code == code
    assert not (tmp_path / "output.wav").exists()


def test_exact_total_duration_limit_is_accepted(tmp_path):
    inference, request, _, _ = prepare(tmp_path, [([0.1] * 4, 4), ([0.2] * 4, 4)])
    assert inference.synthesize(request)["frames"] == 8


@pytest.mark.parametrize("raw", ["［ｎ］", "前［ｎ］後"])
@pytest.mark.parametrize("fail", [False, True])
def test_upstream_receives_once_normalized_text_and_restores_normalizer(
    tmp_path, raw, fail
):
    from irodori_tts import inference_runtime as upstream
    from irodori_tts.text_normalization import normalize_text

    original = upstream.normalize_text
    received = []

    class NormalizingRuntime(Runtime):
        default_text_max_len = 256

        def synthesize(self, request):
            # The fixed upstream runs this before its actual tokenization.
            received.append(upstream.normalize_text(request.text).strip())
            if fail:
                raise RuntimeError("upstream failure")
            return super().synthesize(request)

    inference, request, _, _ = prepare(tmp_path, [])
    inference.runtime = NormalizingRuntime([([0.1], 4)])
    request["text"] = raw
    expected = normalize_text(raw).strip()
    assert expected != normalize_text(expected).strip()
    if fail:
        with pytest.raises(RuntimeError, match="upstream failure"):
            inference.synthesize(request)
    else:
        inference.synthesize(request)
    assert received == [expected]
    assert upstream.normalize_text is original


@pytest.mark.parametrize("ending", ["\n", "\r\n", "\r"])
def test_validation_and_synthesis_share_blank_line_cleanup(tmp_path, ending):
    from irodori_tts import inference_runtime as upstream

    validated_texts = []
    synthesized_texts = []

    class ObservedTokenizer(Tokenizer):
        def encode(self, text):
            validated_texts.append(text)
            return super().encode(text)

    class ObservedRuntime(Runtime):
        default_text_max_len = 256
        default_caption_max_len = 512
        caption_tokenizer = Tokenizer()
        tokenizer = ObservedTokenizer()

        def synthesize(self, request):
            synthesized_texts.append(upstream.normalize_text(request.text).strip())
            return super().synthesize(request)

    inference, request, _, _ = prepare(tmp_path, [])
    inference.runtime = ObservedRuntime([([0.1], 4)])
    inference.load = lambda model: inference.runtime
    original = f"前。{ending} {ending}\t{ending}　{ending}[n]{ending}後。"
    request["text"] = original
    expected = f"前。{ending}後。"
    assert inference.validate(request)["text_tokens"] == len(expected) + 1
    assert validated_texts and all(text == expected for text in validated_texts)
    inference.synthesize(request)
    assert synthesized_texts == [expected]
    assert request["text"] == original
