from types import SimpleNamespace

import pytest

from irodori_worker.runtime import token_counts
from irodori_worker.service import WorkerError


class Tokenizer:
    def encode(self, text):
        # External tokenizer boundary: keyword truncation/max_length is not accepted.
        counts = {"short": 3, "limit": 8, "overflow": 9}
        return SimpleNamespace(numel=lambda: counts[text])


@pytest.fixture
def runtime():
    return SimpleNamespace(
        tokenizer=Tokenizer(),
        caption_tokenizer=Tokenizer(),
        default_text_max_len=8,
        default_caption_max_len=8,
    )


def test_exact_token_limit_is_accepted(runtime):
    assert token_counts(runtime, "limit", "short") == {
        "text_tokens": 8,
        "caption_tokens": 3,
    }


@pytest.mark.parametrize("text,caption", [("overflow", "short"), ("short", "overflow")])
def test_rejects_full_untruncated_token_count(runtime, text, caption):
    with pytest.raises(WorkerError) as error:
        token_counts(runtime, text, caption)
    assert error.value.code == "token_limit"
    assert error.value.status == 422


def test_empty_normalized_text_is_a_semantic_input_error(runtime):
    with pytest.raises(WorkerError) as error:
        token_counts(runtime, "", "short")
    assert error.value.status == 422
    assert error.value.code == "invalid_request"
