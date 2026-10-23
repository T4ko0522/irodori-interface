import pytest

from irodori_worker.model_text import prepare_model_text, remove_blank_lines


@pytest.mark.parametrize("ending", ["\n", "\r\n", "\r"])
def test_empty_lines_are_removed_and_single_line_endings_preserved(ending):
    original = f"前。{ending} {ending}\t{ending}　{ending}後。"
    assert remove_blank_lines(original) == f"前。{ending}後。"
    assert original == f"前。{ending} {ending}\t{ending}　{ending}後。"
    assert remove_blank_lines(f"前。{ending}後。") == f"前。{ending}後。"


def test_lines_emptied_by_upstream_normalization_are_removed():
    pytest.importorskip("irodori_tts.text_normalization")
    assert prepare_model_text("前。\n[n]\n後。") == "前。\n後。"


def test_upstream_normalization_runs_only_once():
    pytest.importorskip("irodori_tts.text_normalization")
    assert prepare_model_text("前［ｎ］後") == "前[n]後"


def test_whitespace_only_is_empty():
    assert remove_blank_lines(" \r\n　\n\t") == ""
