from types import SimpleNamespace

import pytest

from irodori_worker.service import WorkerError
from irodori_worker.text_chunks import split_text


class CharacterTokenizer:
    def encode(self, text):
        return SimpleNamespace(numel=lambda: len(text) + 1)


def test_long_text_preserves_content_and_prefers_sentence_boundaries():
    text = "あいう。えお。かきくけこ"
    chunks = split_text(CharacterTokenizer(), text, 8)
    assert chunks == ["あいう。えお。", "かきくけこ"]
    assert "".join(chunks) == text


def test_long_sentence_and_newlines_preserve_every_character():
    text = "abc\ndefghijkl"
    assert split_text(CharacterTokenizer(), text, 6) == ["abc\n", "defgh", "ijkl"]


def test_unencodable_single_character_is_rejected():
    with pytest.raises(WorkerError) as error:
        split_text(CharacterTokenizer(), "あ", 1)
    assert error.value.code == "text_token_limit"


def test_exact_limit_stays_in_one_chunk():
    assert split_text(CharacterTokenizer(), "あいうえお", 6) == ["あいうえお"]


def test_nonmonotonic_token_counts_use_actual_prefixes():
    class Tokenizer:
        def encode(self, text):
            counts = {"a": 2, "ab": 9, "abc": 3, "abcd": 9, "d": 2}
            return SimpleNamespace(numel=lambda: counts[text])

    assert split_text(Tokenizer(), "abcd", 3) == ["abc", "d"]
