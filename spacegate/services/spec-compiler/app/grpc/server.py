"""gRPC server implementing SpecGate CompilerService."""

from __future__ import annotations

from concurrent import futures
from datetime import datetime, timezone

import grpc
from google.protobuf.timestamp_pb2 import Timestamp

from app.handlers.compile import compile_with_conflicts
from app.repo.contract import ContractNotFoundError, ContractRepository
from app.types.contract import CompileRequest, ContextContract, Source
from specgate.common.v1 import types_pb2
from specgate.compiler.v1 import compiler_pb2, compiler_pb2_grpc

STATUS_TO_PROTO = {
    "READY": types_pb2.CONTRACT_STATUS_READY,
    "STALE": types_pb2.CONTRACT_STATUS_STALE,
    "CONFLICT_PENDING": types_pb2.CONTRACT_STATUS_CONFLICT_PENDING,
}


class CompilerServicer(compiler_pb2_grpc.CompilerServiceServicer):
    def __init__(self, repo: ContractRepository, max_tokens: int | None = None) -> None:
        self._repo = repo
        self._max_tokens = max_tokens

    def CompileContract(
        self,
        request: compiler_pb2.CompileContractRequest,
        context: grpc.ServicerContext,
    ) -> compiler_pb2.CompileContractResponse:
        tenant_id = request.tenant.tenant_id.strip()
        repo_id = request.repository_id.strip()
        if not tenant_id or not repo_id or not request.sources:
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "tenant, repository_id, and sources are required")

        sources = [
            Source(
                ref=src.ref,
                tier=src.tier or 3,
                updatedAt=src.updated_at.ToDatetime(tzinfo=timezone.utc)
                if src.HasField("updated_at")
                else datetime.now(timezone.utc),
                content=src.content,
            )
            for src in request.sources
        ]
        compile_req = CompileRequest(
            tenantId=tenant_id,
            repositoryId=repo_id,
            scope=list(request.scope),
            policyRevision=request.policy_revision or 1,
            policyTreeHash=request.policy_tree_hash or ("0" * 40),
            sources=sources,
        )

        try:
            contract, conflicts = compile_with_conflicts(compile_req, max_tokens=self._max_tokens)
        except ValueError as exc:
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, str(exc))

        self._repo.save_contract(tenant_id, contract, conflicts)
        return compiler_pb2.CompileContractResponse(contract=_to_proto_contract(contract))

    def GetContract(
        self,
        request: compiler_pb2.GetContractRequest,
        context: grpc.ServicerContext,
    ) -> compiler_pb2.GetContractResponse:
        tenant_id = request.tenant.tenant_id.strip()
        if not tenant_id or not request.repository_id or not request.contract_hash:
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "tenant, repository_id, and contract_hash are required")

        try:
            contract = self._repo.get_contract(tenant_id, request.repository_id, request.contract_hash)
        except ContractNotFoundError as exc:
            context.abort(grpc.StatusCode.NOT_FOUND, str(exc))

        return compiler_pb2.GetContractResponse(contract=_to_proto_contract(contract))

    def ResolveConflict(
        self,
        request: compiler_pb2.ResolveConflictRequest,
        context: grpc.ServicerContext,
    ) -> compiler_pb2.ResolveConflictResponse:
        tenant_id = request.tenant.tenant_id.strip()
        if not tenant_id or not request.repository_id or not request.conflict_id or not request.resolution.strip():
            context.abort(
                grpc.StatusCode.INVALID_ARGUMENT,
                "tenant, repository_id, conflict_id, and resolution are required",
            )
        actor = request.tenant.actor.strip() or tenant_id
        try:
            new_status = self._repo.resolve_conflict(
                tenant_id, request.repository_id, request.conflict_id, request.resolution.strip(), actor
            )
        except ContractNotFoundError as exc:
            context.abort(grpc.StatusCode.NOT_FOUND, str(exc))

        return compiler_pb2.ResolveConflictResponse(conflict_id=request.conflict_id, status=new_status)

    def InvalidateContract(
        self,
        request: compiler_pb2.InvalidateContractRequest,
        context: grpc.ServicerContext,
    ) -> compiler_pb2.InvalidateContractResponse:
        tenant_id = request.tenant.tenant_id.strip()
        if not tenant_id or not request.repository_id or request.new_policy_revision < 1:
            context.abort(
                grpc.StatusCode.INVALID_ARGUMENT,
                "tenant, repository_id, and new_policy_revision >= 1 are required",
            )
        count = self._repo.invalidate_contracts(tenant_id, request.repository_id, request.new_policy_revision)
        return compiler_pb2.InvalidateContractResponse(invalidated_count=count)


def _to_proto_contract(contract: ContextContract) -> types_pb2.ContextContract:
    compiled_ts = Timestamp()
    compiled_ts.FromDatetime(contract.compiled_at)

    guardrails = []
    for g in contract.guardrails:
        rule_type = getattr(types_pb2, f"RULE_TYPE_{g.type}", types_pb2.RULE_TYPE_UNSPECIFIED)
        severity = getattr(types_pb2, f"SEVERITY_{g.severity}", types_pb2.SEVERITY_CRITICAL)
        guardrails.append(
            types_pb2.GuardrailRule(
                id=g.id,
                type=rule_type,
                pattern=g.pattern,
                severity=severity,
                source_tier=g.source_tier,
                source_ref=g.source_ref,
                rationale=g.rationale or "",
            )
        )

    criteria = [
        types_pb2.AcceptanceCriterion(id=ac.id, description=ac.description, source_ref=ac.source_ref)
        for ac in contract.acceptance_criteria
    ]
    lessons = [
        types_pb2.AdvisoryLesson(id=l.id, source_ref=l.source_ref, summary=l.summary, similarity=l.similarity)
        for l in contract.advisory_lessons
    ]

    return types_pb2.ContextContract(
        tenant_id=contract.tenant_id,
        repository_id=contract.repository_id,
        scope=contract.scope,
        policy_revision=contract.policy_revision,
        policy_tree_hash=contract.policy_tree_hash,
        contract_hash=contract.contract_hash,
        source_fingerprint=contract.source_fingerprint,
        status=STATUS_TO_PROTO.get(contract.status, types_pb2.CONTRACT_STATUS_READY),
        guardrails=guardrails,
        acceptance_criteria=criteria,
        advisory_lessons=lessons,
        advisory_degraded=contract.advisory_degraded,
        compiled_at=compiled_ts,
    )


def build_grpc_server(repo: ContractRepository, max_tokens: int | None = None, max_workers: int = 8) -> grpc.Server:
    server = grpc.server(futures.ThreadPoolExecutor(max_workers=max_workers))
    compiler_pb2_grpc.add_CompilerServiceServicer_to_server(CompilerServicer(repo, max_tokens=max_tokens), server)
    return server
