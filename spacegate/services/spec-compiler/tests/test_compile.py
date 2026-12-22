from datetime import datetime, timezone
import unittest

from app.handlers.compile import compile_contract
from app.types.contract import CompileRequest


class CompileTests(unittest.TestCase):
    def test_compile_deduplicates_by_authority_and_is_stable(self):
        request = CompileRequest(
            tenantId="tenant-1",
            repositoryId="org/specgate",
            policyRevision=2,
            policyTreeHash="c" * 40,
            sources=[
                {
                    "ref": "docs/adr/001.md",
                    "tier": 4,
                    "updatedAt": datetime(2026, 1, 1, tzinfo=timezone.utc),
                    "content": "FORBID_IMPORT: legacy",
                },
                {
                    "ref": "docs/specs/task-1.md",
                    "tier": 3,
                    "updatedAt": datetime(2026, 2, 1, tzinfo=timezone.utc),
                    "content": "FORBID_IMPORT: legacy\nAC: handles empty input",
                },
            ],
        )
        first = compile_contract(request)
        second = compile_contract(request)
        self.assertEqual(first.contract_hash, second.contract_hash)
        self.assertEqual(first.source_fingerprint, second.source_fingerprint)
        self.assertEqual(len(first.guardrails), 1)
        self.assertEqual(first.guardrails[0].source_ref, "docs/specs/task-1.md")
        self.assertEqual(first.acceptance_criteria[0].description, "handles empty input")
