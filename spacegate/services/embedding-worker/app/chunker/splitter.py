"""Deterministic text chunking and SHA-256 content hashing for deduplicated indexing."""

from __future__ import annotations

import hashlib
from dataclasses import dataclass

DEFAULT_CHUNK_CHARS = 800
DEFAULT_OVERLAP_CHARS = 120


@dataclass(frozen=True)
class TextChunk:
    chunk_index: int
    content: str
    content_sha256: str


def sha256_hex(text: str) -> str:
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def chunk_text(
    text: str,
    max_chars: int = DEFAULT_CHUNK_CHARS,
    overlap_chars: int = DEFAULT_OVERLAP_CHARS,
) -> list[TextChunk]:
    """Split text into deterministic overlapping chunks with content SHA-256 hashes."""
    normalized = " ".join(text.split())
    if not normalized:
        return []
    if max_chars <= 0:
        raise ValueError("max_chars must be positive")
    if overlap_chars < 0 or overlap_chars >= max_chars:
        raise ValueError("overlap_chars must be >= 0 and < max_chars")

    chunks: list[TextChunk] = []
    start = 0
    index = 0
    step = max_chars - overlap_chars

    while start < len(normalized):
        segment = normalized[start : start + max_chars].strip()
        if segment:
            chunks.append(TextChunk(chunk_index=index, content=segment, content_sha256=sha256_hex(segment)))
            index += 1
        if start + max_chars >= len(normalized):
            break
        start += step

    return chunks
