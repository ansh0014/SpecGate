"""Neon PostgreSQL + pgvector persistence for Hybrid Engineering Memory."""

from __future__ import annotations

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
class AdvisoryMatch:
    lesson_id: str
    source_ref: str
    summary: str
    similarity: float


class LessonNotFoundError(Exception):
    """Raised when a lesson ID does not exist for the given tenant."""


class MemoryRepository(Protocol):
    def create_lesson(
        self,
        tenant_id: str,
        repository_id: str,
        source_type: str,
        source_ref: str,
        title: str,
        content: str,
        applies_to: list[str],
    ) -> tuple[str, str]: ...

    def approve_lesson(self, tenant_id: str, lesson_id: str, approved_by: str) -> str: ...

    def deprecate_lesson(self, tenant_id: str, lesson_id: str) -> str: ...

    def search_advisory(
        self,
        tenant_id: str,
        repository_id: str,
        query_embedding: list[float],
        limit: int,
    ) -> list[AdvisoryMatch]: ...

    def close(self) -> None: ...


class PostgresMemoryStore:
    """Thread-safe Neon PostgreSQL + pgvector store with transactional outbox writes."""

    def __init__(self, database_url: str, min_conns: int = 2, max_conns: int = 10) -> None:
        self._pool = ThreadedConnectionPool(min_conns, max_conns, dsn=database_url)

    def close(self) -> None:
        self._pool.closeall()

    def create_lesson(
        self,
        tenant_id: str,
        repository_id: str,
        source_type: str,
        source_ref: str,
        title: str,
        content: str,
        applies_to: list[str],
    ) -> tuple[str, str]:
        conn = self._pool.getconn()
        try:
            with conn:
                with conn.cursor() as cur:
                    cur.execute(
                        """
                        INSERT INTO lessons (
                            tenant_id, repository_id, source_type, source_ref, title, content, applies_to, status
                        ) VALUES (%s, %s, %s, %s, %s, %s, %s, 'DRAFT')
                        RETURNING id::text, status
                        """,
                        (tenant_id, repository_id, source_type, source_ref, title, content, applies_to),
                    )
                    lesson_id, status = cur.fetchone()
                    _write_memory_outbox(
                        cur,
                        event_type="EngineeringLessonCreated",
                        tenant_id=tenant_id,
                        repository_id=repository_id,
                        lesson_id=lesson_id,
                    )
                    return lesson_id, status
        finally:
            self._pool.putconn(conn)

    def approve_lesson(self, tenant_id: str, lesson_id: str, approved_by: str) -> str:
        conn = self._pool.getconn()
        try:
            with conn:
                with conn.cursor() as cur:
                    cur.execute(
                        """
                        UPDATE lessons
                        SET status = 'APPROVED', approved_by = %s, approved_at = NOW()
                        WHERE id = %s AND tenant_id = %s
                        RETURNING repository_id::text, status
                        """,
                        (approved_by, lesson_id, tenant_id),
                    )
                    row = cur.fetchone()
                    if row is None:
                        raise LessonNotFoundError(f"lesson {lesson_id} not found")
                    repository_id, status = row

                    cur.execute(
                        """
                        UPDATE memory_chunks
                        SET status = 'APPROVED'
                        WHERE lesson_id = %s AND tenant_id = %s
                        """,
                        (lesson_id, tenant_id),
                    )
                    _write_memory_outbox(
                        cur,
                        event_type="EngineeringLessonApproved",
                        tenant_id=tenant_id,
                        repository_id=repository_id,
                        lesson_id=lesson_id,
                    )
                    return status
        finally:
            self._pool.putconn(conn)

    def deprecate_lesson(self, tenant_id: str, lesson_id: str) -> str:
        conn = self._pool.getconn()
        try:
            with conn:
                with conn.cursor() as cur:
                    cur.execute(
                        """
                        UPDATE lessons
                        SET status = 'DEPRECATED'
                        WHERE id = %s AND tenant_id = %s
                        RETURNING status
                        """,
                        (lesson_id, tenant_id),
                    )
                    row = cur.fetchone()
                    if row is None:
                        raise LessonNotFoundError(f"lesson {lesson_id} not found")

                    cur.execute(
                        """
                        UPDATE memory_chunks
                        SET status = 'DEPRECATED'
                        WHERE lesson_id = %s AND tenant_id = %s
                        """,
                        (lesson_id, tenant_id),
                    )
                    return row[0]
        finally:
            self._pool.putconn(conn)

    def search_advisory(
        self,
        tenant_id: str,
        repository_id: str,
        query_embedding: list[float],
        limit: int,
    ) -> list[AdvisoryMatch]:
        vector_literal = "[" + ",".join(f"{v:.8f}" for v in query_embedding) + "]"
        conn = self._pool.getconn()
        try:
            with conn.cursor() as cur:
                cur.execute(
                    """
                    SELECT COALESCE(lesson_id::text, id::text), source_ref, content,
                           GREATEST(0.0, 1.0 - (embedding <=> %s::vector)) AS similarity
                    FROM memory_chunks
                    WHERE tenant_id = %s
                      AND repository_id = %s
                      AND status = 'APPROVED'
                    ORDER BY embedding <=> %s::vector
                    LIMIT %s
                    """,
                    (vector_literal, tenant_id, repository_id, vector_literal, limit),
                )
                return [
                    AdvisoryMatch(
                        lesson_id=row[0],
                        source_ref=row[1],
                        summary=row[2],
                        similarity=float(row[3]),
                    )
                    for row in cur.fetchall()
                ]
        finally:
            self._pool.putconn(conn)


def _write_memory_outbox(
    cur: psycopg2.extensions.cursor,
    event_type: str,
    tenant_id: str,
    repository_id: str,
    lesson_id: str,
) -> None:
    event_id = str(uuid.uuid4())
    correlation_id = str(uuid.uuid4())
    occurred = Timestamp()
    occurred.FromDatetime(datetime.now(timezone.utc))

    inner = events_pb2.MemoryEvent(
        repository_id=repository_id,
        lesson_id=lesson_id,
    ).SerializeToString()

    envelope = events_pb2.EventEnvelope(
        event_id=event_id,
        event_type=event_type,
        schema_version=EVENT_SCHEMA_VERSION,
        tenant_id=tenant_id,
        repository_id=repository_id,
        aggregate_type="lesson",
        aggregate_id=lesson_id,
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
            event_type,
            EVENT_SCHEMA_VERSION,
            MEMORY_EVENTS_TOPIC,
            f"{tenant_id}:{repository_id}",
            tenant_id,
            repository_id,
            "lesson",
            lesson_id,
            1,
            correlation_id,
            "",
            psycopg2.Binary(envelope),
        ),
    )
