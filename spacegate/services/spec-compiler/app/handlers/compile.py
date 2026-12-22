import hashlib
import json
from datetime import datetime, timezone

from app.services.budget import check_budget
from app.services.resolver import extract
from app.types.contract import CompileRequest, ContextContract


def compile_contract(request: CompileRequest) -> ContextContract:
    if not request.repository_id or not request.sources:
        raise ValueError("repositoryId and at least one source are required")

    extracted = extract(request.sources)
    canonical = {
        "tenantId": request.tenant_id,
        "repositoryId": request.repository_id,
        "policyRevision": request.policy_revision,
        "policyTreeHash": request.policy_tree_hash,
        "guardrails": [rule.model_dump(by_alias=True, exclude_none=True) for rule in extracted.rules],
        "acceptanceCriteria": [criterion.model_dump(by_alias=True, exclude_none=True) for criterion in extracted.criteria],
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
        status="READY",
        guardrails=extracted.rules,
        acceptanceCriteria=extracted.criteria,
        compiledAt=datetime.now(timezone.utc),
    )
    check_budget(contract)
    return contract
