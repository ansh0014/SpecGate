from __future__ import annotations

import sys
import unittest
from datetime import datetime, timezone
from pathlib import Path

import grpc

ROOT = Path(__file__).resolve().parents[3]
SERVICE_DIR = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(SERVICE_DIR))
sys.path.insert(0, str(ROOT / "shared" / "python"))
sys.path.insert(0, str(ROOT / "shared" / "python" / "specgate_shared" / "gen"))

from app.grpc.server import build_grpc_server
from app.handlers.compile import compile_contract, compile_with_conflicts
from app.repo.contract import ContractNotFoundError
from app.services.budget import count_contract_tokens
from app.types.conflict import ContextConflict
from app.types.contract import AdvisoryLesson, CompileRequest, ContextContract
from specgate.common.v1 import types_pb2
from specgate.compiler.v1 import compiler_pb2, compiler_pb2_grpc


class InMemoryContractRepo:
    def __init__(self) -> None:
        self.contracts: dict[tuple[str, str, str], ContextContract] = {}
        self.conflicts: dict[str, ContextConflict] = {}

    def save_contract(self, tenant_id: str, contract: ContextContract, conflicts: list[ContextConflict]) -> None:
        self.contracts[(tenant_id, contract.repository_id, contract.contract_hash)] = contract
        for c in conflicts:
            self.conflicts[c.id] = c

    def get_contract(self, tenant_id: str, repository_id: str, contract_hash: str) -> ContextContract:
        contract = self.contracts.get((tenant_id, repository_id, contract_hash))
        if contract is None:
            raise ContractNotFoundError(contract_hash)
        return contract

    def resolve_conflict(
        self,
        tenant_id: str,
        repository_id: str,
        conflict_id: str,
        resolution: str,
        resolved_by: str,
    ) -> str:
        conflict = self.conflicts.get(conflict_id)
        if conflict is None or conflict.tenant_id != tenant_id or conflict.repository_id != repository_id:
            raise ContractNotFoundError(conflict_id)
        conflict.status = "RESOLVED"
        return "RESOLVED"

    def invalidate_contracts(self, tenant_id: str, repository_id: str, new_policy_revision: int) -> int:
        count = 0
        for (tid, rid, _), contract in self.contracts.items():
            if tid == tenant_id and rid == repository_id and contract.policy_revision < new_policy_revision:
                if contract.status != "STALE":
                    contract.status = "STALE"
                    count += 1
        return count

    def close(self) -> None:
        return None


class CompileTests(unittest.TestCase):
    def test_compile_deduplicates_by_authority_and_is_stable(self) -> None:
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
        self.assertEqual(first.status, "READY")

    def test_same_tier_contradiction_sets_conflict_pending(self) -> None:
        request = CompileRequest(
            tenantId="tenant-1",
            repositoryId="org/specgate",
            policyRevision=1,
            policyTreeHash="a" * 40,
            sources=[
                {
                    "ref": "docs/spec-a.md",
                    "tier": 2,
                    "updatedAt": datetime(2026, 2, 1, tzinfo=timezone.utc),
                    "content": "FORBID_PATH[CRITICAL]: services/legacy/**",
                },
                {
                    "ref": "docs/spec-b.md",
                    "tier": 2,
                    "updatedAt": datetime(2026, 2, 2, tzinfo=timezone.utc),
                    "content": "REQUIRE_PATH[CRITICAL]: services/legacy/**",
                },
            ],
        )
        contract, conflicts = compile_with_conflicts(request)
        self.assertEqual(contract.status, "CONFLICT_PENDING")
        self.assertEqual(len(conflicts), 1)
        self.assertEqual(conflicts[0].status, "OPEN")

    def test_configurable_tiktoken_budget_prunes_advisory_before_critical(self) -> None:
        request = CompileRequest(
            tenantId="tenant-1",
            repositoryId="org/specgate",
            policyRevision=1,
            policyTreeHash="b" * 40,
            sources=[
                {
                    "ref": ".specgate/rules.md",
                    "tier": 1,
                    "updatedAt": datetime(2026, 2, 1, tzinfo=timezone.utc),
                    "content": "FORBID_IMPORT[CRITICAL]: unsafe\nFORBID_PATTERN[WARNING]: console.log",
                }
            ],
        )
        lessons = [
            AdvisoryLesson(id="low", sourceRef="pm-1", summary="Low relevance lesson " + ("detail " * 40), similarity=0.35),
            AdvisoryLesson(id="high", sourceRef="pm-2", summary="High relevance lesson", similarity=0.95),
        ]
        unpruned, _ = compile_with_conflicts(request, advisory_lessons=lessons, max_tokens=0)
        budget = count_contract_tokens(unpruned) - 25
        pruned, _ = compile_with_conflicts(request, advisory_lessons=lessons, max_tokens=budget)

        # Low-similarity lesson must be pruned first; CRITICAL rule must remain intact
        lesson_ids = [l.id for l in pruned.advisory_lessons]
        self.assertNotIn("low", lesson_ids)
        self.assertTrue(any(r.severity == "CRITICAL" and r.pattern == "unsafe" for r in pruned.guardrails))

    def test_compiler_grpc_compile_get_resolve_and_invalidate(self) -> None:
        repo = InMemoryContractRepo()
        server = build_grpc_server(repo, max_workers=4)
        port = server.add_insecure_port("[::]:0")
        server.start()
        channel = grpc.insecure_channel(f"localhost:{port}")
        try:
            client = compiler_pb2_grpc.CompilerServiceStub(channel)
            tenant = types_pb2.TenantContext(tenant_id="tenant-1", actor="dev-1")

            resp = client.CompileContract(
                compiler_pb2.CompileContractRequest(
                    tenant=tenant,
                    repository_id="repo-1",
                    policy_revision=1,
                    policy_tree_hash="d" * 40,
                    sources=[
                        compiler_pb2.SpecSource(ref="a.md", tier=2, content="ALLOWED_DIRS: services/a/**"),
                        compiler_pb2.SpecSource(ref="b.md", tier=2, content="ALLOWED_DIRS: services/b/**"),
                    ],
                )
            )
            self.assertEqual(resp.contract.status, types_pb2.CONTRACT_STATUS_CONFLICT_PENDING)

            fetched = client.GetContract(
                compiler_pb2.GetContractRequest(
                    tenant=tenant, repository_id="repo-1", contract_hash=resp.contract.contract_hash
                )
            )
            self.assertEqual(fetched.contract.contract_hash, resp.contract.contract_hash)

            conflict_id = next(iter(repo.conflicts.keys()))
            resolved = client.ResolveConflict(
                compiler_pb2.ResolveConflictRequest(
                    tenant=tenant,
                    repository_id="repo-1",
                    conflict_id=conflict_id,
                    resolution="Use services/a/**",
                )
            )
            self.assertEqual(resolved.status, "RESOLVED")

            inv = client.InvalidateContract(
                compiler_pb2.InvalidateContractRequest(
                    tenant=tenant, repository_id="repo-1", new_policy_revision=2
                )
            )
            self.assertEqual(inv.invalidated_count, 1)
        finally:
            channel.close()
            server.stop(grace=1)


if __name__ == "__main__":
    unittest.main()
