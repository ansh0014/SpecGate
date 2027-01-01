"""gRPC server implementing SpecGate MemoryService (advisory semantic memory)."""

from __future__ import annotations

from concurrent import futures
from typing import Protocol

import grpc

from app.repo.store import LessonNotFoundError, MemoryRepository
from specgate.common.v1 import types_pb2
from specgate.memory.v1 import memory_pb2, memory_pb2_grpc

DEFAULT_SEARCH_LIMIT = 5
MAX_SEARCH_LIMIT = 20
VALID_SOURCE_TYPES = {"ADR", "INCIDENT", "LESSON", "VIOLATION"}

STATUS_TO_PROTO = {
    "DRAFT": memory_pb2.MEMORY_STATUS_DRAFT,
    "APPROVED": memory_pb2.MEMORY_STATUS_APPROVED,
    "DEPRECATED": memory_pb2.MEMORY_STATUS_DEPRECATED,
}


class QueryEmbedder(Protocol):
    def embed_query(self, text: str) -> list[float]: ...


class MemoryServicer(memory_pb2_grpc.MemoryServiceServicer):
    def __init__(self, repo: MemoryRepository, embedder: QueryEmbedder) -> None:
        self._repo = repo
        self._embedder = embedder

    def CreateLesson(
        self,
        request: memory_pb2.CreateLessonRequest,
        context: grpc.ServicerContext,
    ) -> memory_pb2.CreateLessonResponse:
        tenant_id = request.tenant.tenant_id.strip()
        repo_id = request.repository_id.strip()
        source_type = request.source_type.strip().upper() or "LESSON"
        if not tenant_id or not repo_id or not request.title.strip() or not request.content.strip():
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "tenant, repository_id, title, and content are required")
        if source_type not in VALID_SOURCE_TYPES:
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, f"unsupported source_type: {source_type}")

        lesson_id, status = self._repo.create_lesson(
            tenant_id=tenant_id,
            repository_id=repo_id,
            source_type=source_type,
            source_ref=request.source_ref.strip() or "manual",
            title=request.title.strip(),
            content=request.content.strip(),
            applies_to=list(request.applies_to),
        )
        return memory_pb2.CreateLessonResponse(
            lesson_id=lesson_id,
            status=STATUS_TO_PROTO.get(status, memory_pb2.MEMORY_STATUS_DRAFT),
        )

    def ApproveLesson(
        self,
        request: memory_pb2.ApproveLessonRequest,
        context: grpc.ServicerContext,
    ) -> memory_pb2.ApproveLessonResponse:
        tenant_id = request.tenant.tenant_id.strip()
        lesson_id = request.lesson_id.strip()
        if not tenant_id or not lesson_id:
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "tenant and lesson_id are required")

        actor = request.tenant.actor.strip() or tenant_id
        try:
            status = self._repo.approve_lesson(tenant_id, lesson_id, actor)
        except LessonNotFoundError as exc:
            context.abort(grpc.StatusCode.NOT_FOUND, str(exc))

        return memory_pb2.ApproveLessonResponse(
            lesson_id=lesson_id,
            status=STATUS_TO_PROTO.get(status, memory_pb2.MEMORY_STATUS_APPROVED),
        )

    def DeprecateLesson(
        self,
        request: memory_pb2.DeprecateLessonRequest,
        context: grpc.ServicerContext,
    ) -> memory_pb2.DeprecateLessonResponse:
        tenant_id = request.tenant.tenant_id.strip()
        lesson_id = request.lesson_id.strip()
        if not tenant_id or not lesson_id:
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "tenant and lesson_id are required")

        try:
            status = self._repo.deprecate_lesson(tenant_id, lesson_id)
        except LessonNotFoundError as exc:
            context.abort(grpc.StatusCode.NOT_FOUND, str(exc))

        return memory_pb2.DeprecateLessonResponse(
            lesson_id=lesson_id,
            status=STATUS_TO_PROTO.get(status, memory_pb2.MEMORY_STATUS_DEPRECATED),
        )

    def SearchAdvisoryMemory(
        self,
        request: memory_pb2.SearchAdvisoryMemoryRequest,
        context: grpc.ServicerContext,
    ) -> memory_pb2.SearchAdvisoryMemoryResponse:
        tenant_id = request.tenant.tenant_id.strip()
        repo_id = request.repository_id.strip()
        query = request.query.strip()
        if not tenant_id or not repo_id or not query:
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "tenant, repository_id, and query are required")

        limit = request.limit or DEFAULT_SEARCH_LIMIT
        limit = max(1, min(limit, MAX_SEARCH_LIMIT))

        try:
            query_vec = self._embedder.embed_query(query)
        except Exception as exc:
            context.abort(grpc.StatusCode.UNAVAILABLE, f"embedding provider unavailable: {exc}")

        matches = self._repo.search_advisory(tenant_id, repo_id, query_vec, limit)
        lessons = [
            types_pb2.AdvisoryLesson(
                id=m.lesson_id,
                source_ref=m.source_ref,
                summary=m.summary,
                similarity=m.similarity,
            )
            for m in matches
        ]
        return memory_pb2.SearchAdvisoryMemoryResponse(lessons=lessons)


def build_grpc_server(repo: MemoryRepository, embedder: QueryEmbedder, max_workers: int = 8) -> grpc.Server:
    server = grpc.server(futures.ThreadPoolExecutor(max_workers=max_workers))
    memory_pb2_grpc.add_MemoryServiceServicer_to_server(MemoryServicer(repo, embedder), server)
    return server
