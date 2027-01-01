"""Neon PostgreSQL + pgvector chunk storage with content SHA-256 deduplication."""

from __future__ import annotations

import json
import uuid
from dataclasses import dataclass
from datetime import datetime, timezone
from typing import Protocol

import psycopg2
from psycopg2.pool import ThreadedConnectionPool
from google.protobuf.timestamp_pb2 import Timestamp

from specgate.events.v1 import events_pb2

MEMORY_EVENTS_TOPIC = "specgate.memory.events"
EVENT_SCHEMA_VERSION = 1


@dataclass(frozen=True)
class LessonDocument:
    lesson_id: str
    tenant_id: str
    repository_id: str
    source_type: str
    source_ref: str
    status: str
    content: str


@dataclass(frozen=True)
class EmbeddedChunk:
    chunk_index: int
    content: str
    content_sha256: str
    embedding: list[float]


class ChunkRepository(Protocol):
    def find_existing_hashes(
        self,
        tenant_id: str,
        repository_id: str,
        model_version: str,
        hashes: list[str],
    ) -> set[str]: ...

    def upsert_chunks(
        self,
        doc: LessonDocument,
        model_version: str,
        chunks: list[EmbeddedChunk],
    ) -> int: ...

    def fetch_unindexed_approved_lessons(self, model_version: str, limit: int = 25) -> list[LessonDocument]: ...

    def close(self) -> None: ...


class PostgresChunkStore:
    def __init__(self, database_url: str, min_conns: int = 1, max_conns: int = 8) -> None:
        self._pool = ThreadedConnectionPool(min_conns, max_conns, dsn=database_url)

    def close(self) -> None:
        self._pool.closeall()

    def find_existing_hashes(
        self,
        tenant_id: str,
        repository_id: str,
        model_version: str,
        hashes: list[str],
    ) -> set[str]:
        if not hashes:
            return set()
        conn = self._pool.getconn()
        try:
            with conn.cursor() as cur:
                cur.execute(
                    """
                    SELECT content_sha256
                    FROM memory_chunks
                    WHERE tenant_id = %s
                      AND repository_id = %s
                      AND embedding_model_version = %s
                      AND content_sha256 = ANY(%s)
                    """,
                    (tenant_id, repository_id, model_version, hashes),
                )
                return {row[0] for row in cur.fetchall()}
        finally:
            self._pool.putconn(conn)

    def upsert_chunks(
        self,
        doc: LessonDocument,
        model_version: str,
        chunks: list[EmbeddedChunk],
    ) -> int:
        if not chunks:
            return 0
        conn = self._pool.getconn()
        try:
            with conn:
                with conn.cursor() as cur:
                    inserted = 0
                    for chunk in chunks:
                        vec_literal = "[" + ",".join(f"{v:.8f}" for v in chunk.embedding) + "]"
                        cur.execute(
                            """
                            INSERT INTO memory_chunks (
                                lesson_id, tenant_id, repository_id, source_type, source_ref, status,
                                chunk_index, content, content_sha256, embedding_model_version, metadata, embedding
                            ) VALUES (%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s::jsonb,%s::vector)
                            ON CONFLICT (tenant_id, repository_id, content_sha256, embedding_model_version)
                            DO NOTHING
                            """,
                            (
                                doc.lesson_id,
                                doc.tenant_id,
                                doc.repository_id,
                                doc.source_type,
                                doc.source_ref,
                                doc.status,
                                chunk.chunk_index,
                                chunk.content,
                                chunk.content_sha256,
                                model_version,
                                json.dumps({"lessonId": doc.lesson_id}),
                                vec_literal,
                            ),
                        )
                        inserted += cur.rowcount

                    if inserted > 0:
                        _write_indexed_outbox(cur, doc, model_version, inserted)
                    return inserted
        finally:
            self._pool.putconn(conn)

    def fetch_unindexed_approved_lessons(self, model_version: str, limit: int = 25) -> list[LessonDocument]:
        conn = self._pool.getconn()
        try:
            with conn.cursor() as cur:
                cur.execute(
                    """
                    SELECT l.id::text, l.tenant_id::text, l.repository_id::text,
                           l.source_type, l.source_ref, l.status, l.content
                    FROM lessons l
                    WHERE l.status = 'APPROVED'
                      AND NOT EXISTS (
                          SELECT 1 FROM memory_chunks mc
                          WHERE mc.lesson_id = l.id AND mc.embedding_model_version = %s
                      )
                    ORDER BY l.approved_at ASC NULLS LAST
                    LIMIT %s
                    """,
                    (model_version, limit),
                )
                return [
                    LessonDocument(
                        lesson_id=row[0],
                        tenant_id=row[1],
                        repository_id=row[2],
                        source_type=row[3],
                        source_ref=row[4],
                        status=row[5],
                        content=row[6],
                    )
                    for row in cur.fetchall()
                ]
        finally:
            self._pool.putconn(conn)


def _write_indexed_outbox(
    cur: psycopg2.extensions.cursor,
    doc: LessonDocument,
    model_version: str,
    chunks_indexed: int,
) -> None:
    event_id = str(uuid.uuid4())
    correlation_id = str(uuid.uuid4())
    occurred = Timestamp()
    occurred.FromDatetime(datetime.now(timezone.utc))

    inner = events_pb2.MemoryEvent(
        repository_id=doc.repository_id,
        lesson_id=doc.lesson_id,
        embedding_model_version=model_version,
        chunks_indexed=chunks_indexed,
    ).SerializeToString()

    envelope = events_pb2.EventEnvelope(
        event_id=event_id,
        event_type="MemoryIndexed",
        schema_version=EVENT_SCHEMA_VERSION,
        tenant_id=doc.tenant_id,
        repository_id=doc.repository_id,
        aggregate_type="lesson",
        aggregate_id=doc.lesson_id,
        aggregate_revision=1,
        correlation_id=correlation_id,
        occurred_at=occurred,
        payload=inner,
    ).SerializeToString()

    cur.execute(
        """
        INSERT INTO outbox_events (
            event_id, event_type, schema_version, topic, partition_key,
            tenant_id, repository_id, aggregate_type, aggregate_id,
            aggregate_revision, correlation_id, traceparent, payload
        ) VALUES (%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s)
        """,
        (
            event_id,
            "MemoryIndexed",
            EVENT_SCHEMA_VERSION,
            MEMORY_EVENTS_TOPIC,
            f"{doc.tenant_id}:{doc.repository_id}",
            doc.tenant_id,
            doc.repository_id,
            "lesson",
            doc.lesson_id,
            1,
            correlation_id,
            "",
            psycopg2.Binary(envelope),
        ),
    )
