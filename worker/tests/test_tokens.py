from types import SimpleNamespace

import pytest

from irodori_worker.runtime import token_counts
from irodori_worker.service import WorkerError


class Tokenizer:
    def encode(self, text):
        return SimpleNamespace(numel=lambda: len(text) + 1)


@pytest.fixture
def runtime():
    return SimpleNamespace(
        tokenizer=Tokenizer(),
        caption_tokenizer=Tokenizer(),
        default_text_max_len=8,
        default_caption_max_len=8,
    )


def test_long_text_is_validated_as_chunks(runtime):
    assert token_counts(runtime, "abcdefghijklmnop", "short") == {
        "text_tokens": 17,
        "caption_tokens": 6,
    }


def test_caption_overflow_is_distinguished(runtime):
    with pytest.raises(WorkerError) as error:
        token_counts(runtime, "short", "overflow")
    assert error.value.code == "caption_token_limit"
    assert error.value.status == 422


def test_empty_normalized_text_is_a_semantic_input_error(runtime):
    with pytest.raises(WorkerError) as error:
        token_counts(runtime, "", "short")
    assert error.value.status == 422
    assert error.value.code == "invalid_normalized_text"
