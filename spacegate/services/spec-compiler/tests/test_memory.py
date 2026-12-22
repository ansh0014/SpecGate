import unittest

from pydantic import ValidationError

from app.types.memory import MemoryChunk, MemorySearch, MemorySource


class MemoryTypeTests(unittest.TestCase):
    def test_memory_source_accepts_camel_and_snake_case(self):
        source = MemorySource(
            tenantId="tenant-1",
            repositoryId="org/specgate",
            sourceType="ADR",
            sourceRef="docs/adr/001.md",
            content="All services must use REST instead of gRPC.",
        )
        self.assertEqual(source.tenant_id, "tenant-1")
        self.assertEqual(source.source_type, "ADR")
        self.assertEqual(source.status, "DRAFT")

        chunk = MemoryChunk(
            tenant_id="tenant-1",
            repository_id="org/specgate",
            source_type="INCIDENT",
            source_ref="INC-42",
            status="APPROVED",
            content="Avoid unbounded retries.",
            chunk_index=0,
            content_sha256="a" * 64,
            embedding_model_version="text-embedding-3-small:v1",
        )
        self.assertEqual(chunk.chunk_index, 0)
        self.assertEqual(chunk.status, "APPROVED")

    def test_memory_search_bounds(self):
        search = MemorySearch(tenantId="tenant-1", query="gRPC policy", limit=5)
        self.assertEqual(search.limit, 5)
        with self.assertRaises(ValidationError):
            MemorySearch(tenantId="tenant-1", query="gRPC policy", limit=100)
