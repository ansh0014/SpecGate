"""Context Contract compilation pipeline: extract -> conflict check -> budget prune -> hash."""

from __future__ import annotations

import hashlib
import json
from datetime import datetime, timezone

from app.services.budget import check_budget, prune_to_token_budget
from app.services.resolver import extract
from app.types.conflict import ContextConflict
from app.types.contract import AdvisoryLesson, CompileRequest, ContextContract, GuardrailRule, PolicyException


def compile_with_conflicts(
    request: CompileRequest,
    extra_guardrails: list[GuardrailRule] | None = None,
    exceptions: list[PolicyException] | None = None,
    advisory_lessons: list[AdvisoryLesson] | None = None,
    advisory_degraded: bool = False,
    max_tokens: int | None = None,
) -> tuple[ContextContract, list[ContextConflict]]:
    if not request.repository_id or not request.sources:
        raise ValueError("repositoryId and at least one source are required")

    extracted = extract(
        request.sources,
        tenant_id=request.tenant_id,
        repository_id=request.repository_id,
    )

    merged_rules = list(extracted.rules)
    seen = {(r.type, r.pattern) for r in merged_rules}
    for rule in extra_guardrails or []:
        if (rule.type, rule.pattern) not in seen:
            seen.add((rule.type, rule.pattern))
            merged_rules.append(rule)

    status = "CONFLICT_PENDING" if extracted.conflicts else "READY"

    canonical = {
        "tenantId": request.tenant_id,
        "repositoryId": request.repository_id,
        "policyRevision": request.policy_revision,
        "policyTreeHash": request.policy_tree_hash,
        "guardrails": [rule.model_dump(by_alias=True, exclude_none=True) for rule in merged_rules],
        "acceptanceCriteria": [
            criterion.model_dump(by_alias=True, exclude_none=True) for criterion in extracted.criteria
        ],
    }
    encoded = json.dumps(canonical, sort_keys=True, separators=(",", ":"), ensure_ascii=False)
    contract_hash = hashlib.sha256(encoded.encode()).hexdigest()

    contract = ContextContract(
        tenantId=request.tenant_id,
        repositoryId=request.repository_id,
        scope=request.scope,
        policyRevision=request.policy_revision,
        policyTreeHash=request.policy_tree_hash,
        contractHash=contract_hash,
        sourceFingerprint=extracted.source_fingerprint,
        status=status,
        guardrails=merged_rules,
        exceptions=list(exceptions or []),
        acceptanceCriteria=extracted.criteria,
        advisoryLessons=list(advisory_lessons or []),
        advisoryDegraded=advisory_degraded,
        compiledAt=datetime.now(timezone.utc),
    )

    contract = prune_to_token_budget(contract, max_tokens=max_tokens)
    check_budget(contract)
    return contract, extracted.conflicts


def compile_contract(request: CompileRequest, max_tokens: int | None = None) -> ContextContract:
    contract, _ = compile_with_conflicts(request, max_tokens=max_tokens)
    return contract
