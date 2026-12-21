import hashlib
import json
from datetime import datetime, timezone

from app.services.budget import check_budget
from app.services.resolver import extract
from app.types.contract import CompileRequest, ContextContract


def compile_contract(request: CompileRequest) -> ContextContract:
    if not request.issue_key or not request.sources:
        raise ValueError("issueKey and at least one source are required")
    extracted = extract(request.sources)
    canonical = {
        "issueKey": request.issue_key,
        "guardrails": [r.model_dump(by_alias=True, exclude_none=True) for r in extracted.rules],
        "acceptanceCriteria": [a.model_dump(by_alias=True, exclude_none=True) for a in extracted.criteria],
    }
    encoded = json.dumps(canonical, sort_keys=True, separators=(",", ":"), ensure_ascii=False)
    contract_hash = hashlib.sha256(encoded.encode()).hexdigest()
    contract = ContextContract(
        issueKey=request.issue_key, contractHash=contract_hash,
        sourceFingerprint=extracted.source_fingerprint, status="READY",
        guardrails=extracted.rules, acceptanceCriteria=extracted.criteria,
        compiledAt=datetime.now(timezone.utc),
    )
    check_budget(contract)
    return contract
