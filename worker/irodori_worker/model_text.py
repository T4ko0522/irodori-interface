"""Prepare model input while leaving the stored user text untouched."""


def remove_blank_lines(text: str) -> str:
    # Retain each nonblank line's own ending (LF, CRLF or CR).
    return "".join(
        line for line in text.splitlines(keepends=True) if line.strip()
    ).strip()


def prepare_model_text(text: str) -> str:
    from irodori_tts.text_normalization import normalize_text

    # Normalize once, then also remove lines emptied by that normalization.
    return remove_blank_lines(normalize_text(text))
