from __future__ import annotations

import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
SERVICE_DIR = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(SERVICE_DIR))
sys.path.insert(0, str(ROOT / "shared" / "python"))
sys.path.insert(0, str(ROOT / "shared" / "python" / "specgate_shared" / "gen"))

from app.chunker.splitter import chunk_text
from app.indexer.worker import EmbeddingIndexer
from app.repo.store import EmbeddedChunk, LessonDocument


class CountingStubEmbedder:
    def __init__(self) -> None:
        self.calls = 0

    @property
    def model_version(self) -> str:
        return "stub-embed:v1"

    def embed_batch(self, texts: list[str]) -> list[list[float]]:
        self.calls += 1
        return [[float(len(t)), 0.5, 0.25] for t in texts]


class InMemoryChunkRepo:
    def __init__(self) -> None:
        self.rows: dict[tuple[str, str, str, str], EmbeddedChunk] = {}

    def find_existing_hashes(
        self,
        tenant_id: str,
        repository_id: str,
        model_version: str,
        hashes: list[str],
    ) -> set[str]:
        return {h for h in hashes if (tenant_id, repository_id, h, model_version) in self.rows}

    def upsert_chunks(self, doc: LessonDocument, model_version: str, chunks: list[EmbeddedChunk]) -> int:
        inserted = 0
        for chunk in chunks:
            key = (doc.tenant_id, doc.repository_id, chunk.content_sha256, model_version)
            if key not in self.rows:
                self.rows[key] = chunk
                inserted += 1
        return inserted

    def fetch_unindexed_approved_lessons(self, model_version: str, limit: int = 25) -> list[LessonDocument]:
        return []

    def close(self) -> None:
        return None


class EmbeddingWorkerTests(unittest.TestCase):
    def test_chunk_text_overlap_and_determinism(self) -> None:
        text = "A" * 1500
        first = chunk_text(text, max_chars=800, overlap_chars=100)
        second = chunk_text(text, max_chars=800, overlap_chars=100)
        self.assertGreaterEqual(len(first), 2)
        self.assertEqual(first, second)

    def test_indexer_deduplicates_and_skips_second_embed_call(self) -> None:
        repo = InMemoryChunkRepo()
        embedder = CountingStubEmbedder()
        indexer = EmbeddingIndexer(repo, embedder)

        doc = LessonDocument(
            lesson_id="lesson-1",
            tenant_id="tenant-1",
            repository_id="repo-1",
            source_type="LESSON",
            source_ref="adr-009",
            status="APPROVED",
            content="Always write outbox events inside the same database transaction as domain state changes.",
        )

        first = indexer.index_lesson(doc)
        self.assertEqual(first.indexed_chunks, 1)
        self.assertEqual(first.skipped_duplicates, 0)
        self.assertEqual(embedder.calls, 1)

        # Re-indexing the same content must skip the embedding API call completely
        second = indexer.index_lesson(doc)
        self.assertEqual(second.indexed_chunks, 0)
        self.assertEqual(second.skipped_duplicates, 1)
        self.assertEqual(embedder.calls, 1)


if __name__ == "__main__":
    unittest.main()
