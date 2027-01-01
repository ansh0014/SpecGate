"""Embedding indexer pipeline: chunk -> SHA-256 deduplicate -> batch embed -> persist."""

from __future__ import annotations

from dataclasses import dataclass

from app.chunker.splitter import chunk_text
from app.embedder.client import EmbeddingClient
from app.repo.store import ChunkRepository, EmbeddedChunk, LessonDocument


@dataclass(frozen=True)
class IndexResult:
    lesson_id: str
    total_chunks: int
    skipped_duplicates: int
    indexed_chunks: int


class EmbeddingIndexer:
    def __init__(self, repo: ChunkRepository, embedder: EmbeddingClient) -> None:
        self._repo = repo
        self._embedder = embedder

    def index_lesson(self, doc: LessonDocument) -> IndexResult:
        chunks = chunk_text(doc.content)
        if not chunks:
            return IndexResult(doc.lesson_id, 0, 0, 0)

        hashes = [c.content_sha256 for c in chunks]
        existing = self._repo.find_existing_hashes(
            tenant_id=doc.tenant_id,
            repository_id=doc.repository_id,
            model_version=self._embedder.model_version,
            hashes=hashes,
        )

        new_chunks = [c for c in chunks if c.content_sha256 not in existing]
        if not new_chunks:
            return IndexResult(
                lesson_id=doc.lesson_id,
                total_chunks=len(chunks),
                skipped_duplicates=len(chunks),
                indexed_chunks=0,
            )

        vectors = self._embedder.embed_batch([c.content for c in new_chunks])
        embedded = [
            EmbeddedChunk(
                chunk_index=chunk.chunk_index,
                content=chunk.content,
                content_sha256=chunk.content_sha256,
                embedding=vec,
            )
            for chunk, vec in zip(new_chunks, vectors, strict=True)
        ]

        inserted = self._repo.upsert_chunks(doc, self._embedder.model_version, embedded)
        return IndexResult(
            lesson_id=doc.lesson_id,
            total_chunks=len(chunks),
            skipped_duplicates=len(chunks) - len(new_chunks),
            indexed_chunks=inserted,
        )

    def run_once(self, batch_limit: int = 25) -> list[IndexResult]:
        pending = self._repo.fetch_unindexed_approved_lessons(self._embedder.model_version, limit=batch_limit)
        return [self.index_lesson(doc) for doc in pending]
