"""Split normalized text without dropping characters or exceeding tokenizer limits."""

from typing import Any

from .service import WorkerError


def split_text(tokenizer: Any, text: str, max_tokens: int) -> list[str]:
    if not text.strip():
        raise WorkerError(
            "invalid_normalized_text", "Text is empty after normalization.", 422
        )
    chunks: list[str] = []
    remaining = text
    while remaining:
        if int(tokenizer.encode(remaining).numel()) <= max_tokens:
            chunks.append(remaining)
            break
        # Count actual prefixes: subword token counts need not be monotonic.
        fitting = [
            end
            for end in range(1, len(remaining) + 1)
            if remaining[:end].strip()
            and int(tokenizer.encode(remaining[:end]).numel()) <= max_tokens
        ]
        if not fitting:
            raise WorkerError(
                "text_token_limit", "Text cannot be split within the token limit.", 422
            )
        boundaries = [
            end for end in fitting if remaining[end - 1] in "。！？.!?\n、，,；;"
        ]
        end = boundaries[-1] if boundaries else fitting[-1]
        chunks.append(remaining[:end])
        remaining = remaining[end:]
    return chunks
