from __future__ import annotations

import math
import sys
import unittest
from pathlib import Path

import grpc

ROOT = Path(__file__).resolve().parents[3]
SERVICE_DIR = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(SERVICE_DIR))
sys.path.insert(0, str(ROOT / "shared" / "python"))
sys.path.insert(0, str(ROOT / "shared" / "python" / "specgate_shared" / "gen"))

from app.grpc.server import build_grpc_server
from app.repo.store import AdvisoryMatch, LessonNotFoundError
from specgate.common.v1 import types_pb2
from specgate.memory.v1 import memory_pb2, memory_pb2_grpc


def _cosine_similarity(a: list[float], b: list[float]) -> float:
    dot = sum(x * y for x, y in zip(a, b, strict=True))
    norm_a = math.sqrt(sum(x * x for x in a))
    norm_b = math.sqrt(sum(y * y for y in b))
    if norm_a == 0 or norm_b == 0:
        return 0.0
    return dot / (norm_a * norm_b)


class StubEmbedder:
    def embed_query(self, text: str) -> list[float]:
        lowered = text.lower()
        return [
            1.0 if "proxy" in lowered or "header" in lowered else 0.0,
            1.0 if "migration" in lowered or "sql" in lowered else 0.0,
            0.5,
        ]


class InMemoryMemoryRepo:
    def __init__(self, embedder: StubEmbedder) -> None:
        self._embedder = embedder
        self._seq = 0
        self._lessons: dict[str, dict] = {}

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
        self._seq += 1
        lesson_id = f"lesson-{self._seq}"
        self._lessons[lesson_id] = {
            "id": lesson_id,
            "tenant_id": tenant_id,
            "repository_id": repository_id,
            "source_ref": source_ref,
            "content": content,
            "status": "DRAFT",
            "embedding": self._embedder.embed_query(f"{title} {content}"),
        }
        return lesson_id, "DRAFT"

    def approve_lesson(self, tenant_id: str, lesson_id: str, approved_by: str) -> str:
        item = self._lessons.get(lesson_id)
        if not item or item["tenant_id"] != tenant_id:
            raise LessonNotFoundError(lesson_id)
        item["status"] = "APPROVED"
        return "APPROVED"

    def deprecate_lesson(self, tenant_id: str, lesson_id: str) -> str:
        item = self._lessons.get(lesson_id)
        if not item or item["tenant_id"] != tenant_id:
            raise LessonNotFoundError(lesson_id)
        item["status"] = "DEPRECATED"
        return "DEPRECATED"

    def search_advisory(
        self,
        tenant_id: str,
        repository_id: str,
        query_embedding: list[float],
        limit: int,
    ) -> list[AdvisoryMatch]:
        scored: list[AdvisoryMatch] = []
        for item in self._lessons.values():
            if (
                item["tenant_id"] != tenant_id
                or item["repository_id"] != repository_id
                or item["status"] != "APPROVED"
            ):
                continue
            sim = _cosine_similarity(query_embedding, item["embedding"])
            scored.append(
                AdvisoryMatch(
                    lesson_id=item["id"],
                    source_ref=item["source_ref"],
                    summary=item["content"],
                    similarity=sim,
                )
            )
        scored.sort(key=lambda m: m.similarity, reverse=True)
        return scored[:limit]

    def close(self) -> None:
        return None


class HybridMemoryGRPCTests(unittest.TestCase):
    def setUp(self) -> None:
        self.embedder = StubEmbedder()
        self.repo = InMemoryMemoryRepo(self.embedder)
        self.server = build_grpc_server(self.repo, self.embedder, max_workers=4)
        port = self.server.add_insecure_port("[::]:0")
        self.server.start()
        self.channel = grpc.insecure_channel(f"localhost:{port}")
        self.client = memory_pb2_grpc.MemoryServiceStub(self.channel)

    def tearDown(self) -> None:
        self.channel.close()
        self.server.stop(grace=1)

    def test_lifecycle_draft_approved_deprecated_and_tenant_isolation(self) -> None:
        tenant_a = types_pb2.TenantContext(tenant_id="tenant-a", actor="dev-a")
        tenant_b = types_pb2.TenantContext(tenant_id="tenant-b", actor="dev-b")

        created = self.client.CreateLesson(
            memory_pb2.CreateLessonRequest(
                tenant=tenant_a,
                repository_id="repo-1",
                source_type="INCIDENT",
                source_ref="postmortem-42",
                title="Reverse proxy header spoofing",
                content="Never trust X-Tenant-Id header behind reverse proxy.",
            )
        )
        self.assertEqual(created.status, memory_pb2.MEMORY_STATUS_DRAFT)

        # DRAFT lessons must NOT appear in advisory search
        before = self.client.SearchAdvisoryMemory(
            memory_pb2.SearchAdvisoryMemoryRequest(tenant=tenant_a, repository_id="repo-1", query="proxy header")
        )
        self.assertEqual(len(before.lessons), 0)

        # Approve -> now returned for tenant-a, hidden from tenant-b
        approved = self.client.ApproveLesson(
            memory_pb2.ApproveLessonRequest(tenant=tenant_a, lesson_id=created.lesson_id)
        )
        self.assertEqual(approved.status, memory_pb2.MEMORY_STATUS_APPROVED)

        after = self.client.SearchAdvisoryMemory(
            memory_pb2.SearchAdvisoryMemoryRequest(tenant=tenant_a, repository_id="repo-1", query="proxy header")
        )
        self.assertEqual(len(after.lessons), 1)
        self.assertEqual(after.lessons[0].id, created.lesson_id)
        self.assertGreater(after.lessons[0].similarity, 0.9)

        other_tenant = self.client.SearchAdvisoryMemory(
            memory_pb2.SearchAdvisoryMemoryRequest(tenant=tenant_b, repository_id="repo-1", query="proxy header")
        )
        self.assertEqual(len(other_tenant.lessons), 0)

        # Deprecate -> immediately excluded from search
        deprecated = self.client.DeprecateLesson(
            memory_pb2.DeprecateLessonRequest(tenant=tenant_a, lesson_id=created.lesson_id)
        )
        self.assertEqual(deprecated.status, memory_pb2.MEMORY_STATUS_DEPRECATED)

        after_dep = self.client.SearchAdvisoryMemory(
            memory_pb2.SearchAdvisoryMemoryRequest(tenant=tenant_a, repository_id="repo-1", query="proxy header")
        )
        self.assertEqual(len(after_dep.lessons), 0)


if __name__ == "__main__":
    unittest.main()
