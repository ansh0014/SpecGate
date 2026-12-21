import unittest

from pydantic import ValidationError

from app.types.memory import MemoryChunk, MemorySearch, MemorySource


class MemoryTypeTests(unittest.TestCase):
    def test_memory_source_accepts_camel_and_snake_case(self):
        src = MemorySource(
            tenantId="tenant-1",
            sourceType="ADR",
            sourceRef="confluence:page:101",
            content="All services must use REST instead of gRPC.",
        )
        self.assertEqual(src.tenant_id, "tenant-1")
        self.assertEqual(src.source_type, "ADR")

        chunk = MemoryChunk(
            tenant_id="tenant-1",
            source_type="INCIDENT",
            source_ref="INC-42",
            content="Avoid unbounded retries.",
            chunk_index=0,
        )
        self.assertEqual(chunk.chunk_index, 0)

    def test_memory_search_bounds(self):
        search = MemorySearch(tenantId="tenant-1", query="gRPC policy", limit=5)
        self.assertEqual(search.limit, 5)
        with self.assertRaises(ValidationError):
            MemorySearch(tenantId="tenant-1", query="gRPC policy", limit=100)
