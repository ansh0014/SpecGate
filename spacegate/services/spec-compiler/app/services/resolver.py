"""Deterministic spec directive extraction and same-tier contradiction detection."""

from __future__ import annotations

import hashlib
import json
import re
from dataclasses import dataclass
from datetime import datetime, timezone

from app.types.conflict import ContextConflict
from app.types.contract import AcceptanceCriterion, GuardrailRule, Source

RULE_PATTERN = re.compile(
    r"^(FORBID_IMPORT|FORBID_PATTERN|FORBID_CONFIG|FORBID_PATH|REQUIRE_PATH|REQUIRE_TEST|ALLOWED_DIRS)"
    r"(?:\[(CRITICAL|WARNING)\])?:\s*(.+)$",
    re.I,
)
AC_PATTERN = re.compile(r"^(?:AC|ACCEPTANCE):\s*(.+)$", re.I)


def _as_text(content: str | dict) -> str:
    return content if isinstance(content, str) else json.dumps(content, sort_keys=True)


@dataclass
class Extraction:
    rules: list[GuardrailRule]
    criteria: list[AcceptanceCriterion]
    conflicts: list[ContextConflict]
    source_fingerprint: str


def extract(sources: list[Source], tenant_id: str = "", repository_id: str = "") -> Extraction:
    """Extract explicit directives, resolve cross-tier precedence, and flag same-tier contradictions."""
    ordered = sorted(sources, key=lambda s: (s.tier, -s.updated_at.timestamp(), s.ref))
    normalized = [
        {"ref": s.ref, "tier": s.tier, "updatedAt": s.updated_at.isoformat(), "content": _as_text(s.content)}
        for s in ordered
    ]
    raw = json.dumps(normalized, sort_keys=True, separators=(",", ":"), ensure_ascii=False)
    fingerprint = hashlib.sha256(raw.encode()).hexdigest()

    rules: list[GuardrailRule] = []
    criteria: list[AcceptanceCriterion] = []
    seen_rules: dict[tuple[str, str], GuardrailRule] = {}
    seen_criteria: set[str] = set()
    raw_rules: list[GuardrailRule] = []

    for source in ordered:
        for line in _as_text(source.content).splitlines():
            stripped = line.strip()
            match = RULE_PATTERN.match(stripped)
            if match:
                kind = match.group(1).upper()
                severity = (match.group(2) or "CRITICAL").upper()
                pattern = match.group(3).strip()
                rule_id = hashlib.sha256(f"{kind}:{pattern}".encode()).hexdigest()[:12]
                candidate = GuardrailRule(
                    id=rule_id,
                    type=kind,
                    pattern=pattern,
                    severity=severity,
                    sourceTier=source.tier,
                    sourceRef=source.ref,
                )
                raw_rules.append(candidate)
                key = (kind, pattern)
                if key not in seen_rules:
                    seen_rules[key] = candidate
                    rules.append(candidate)
                continue

            ac_match = AC_PATTERN.match(stripped)
            if ac_match:
                description = ac_match.group(1).strip()
                if description not in seen_criteria:
                    seen_criteria.add(description)
                    criterion_id = hashlib.sha256(description.encode()).hexdigest()[:12]
                    criteria.append(
                        AcceptanceCriterion(id=criterion_id, description=description, sourceRef=source.ref)
                    )

    conflicts = detect_conflicts(raw_rules, tenant_id=tenant_id, repository_id=repository_id)
    return Extraction(rules=rules, criteria=criteria, conflicts=conflicts, source_fingerprint=fingerprint)


def detect_conflicts(
    rules: list[GuardrailRule],
    tenant_id: str = "",
    repository_id: str = "",
) -> list[ContextConflict]:
    """Detect deterministic same-tier contradictions without guessing developer intent."""
    conflicts: list[ContextConflict] = []
    seen_ids: set[str] = set()
    now = datetime.now(timezone.utc)

    def _record(details: str, refs: list[str]) -> None:
        sorted_refs = sorted(set(refs))
        cid = hashlib.sha256(f"{details}|{'|'.join(sorted_refs)}".encode()).hexdigest()[:12]
        if cid in seen_ids:
            return
        seen_ids.add(cid)
        conflicts.append(
            ContextConflict(
                id=cid,
                tenantId=tenant_id,
                repositoryId=repository_id,
                details=details,
                status="OPEN",
                sourceRefs=sorted_refs,
                createdAt=now,
            )
        )

    for i, left in enumerate(rules):
        for right in rules[i + 1 :]:
            if left.source_tier != right.source_tier or left.source_ref == right.source_ref:
                continue

            # 1. Same path both forbidden and required at the same authority tier
            if (
                {left.type, right.type} == {"FORBID_PATH", "REQUIRE_PATH"}
                and left.pattern == right.pattern
            ):
                _record(
                    f"Tier-{left.source_tier} contradiction: FORBID_PATH and REQUIRE_PATH both target '{left.pattern}'",
                    [left.source_ref, right.source_ref],
                )

            # 2. Divergent ALLOWED_DIRS at the same authority tier
            if (
                left.type == "ALLOWED_DIRS"
                and right.type == "ALLOWED_DIRS"
                and left.pattern != right.pattern
            ):
                _record(
                    f"Tier-{left.source_tier} contradiction: conflicting ALLOWED_DIRS ('{left.pattern}' vs '{right.pattern}')",
                    [left.source_ref, right.source_ref],
                )

            # 3. Same rule declared with conflicting severities at the same authority tier
            if (
                left.type == right.type
                and left.pattern == right.pattern
                and left.severity != right.severity
            ):
                _record(
                    f"Tier-{left.source_tier} contradiction: {left.type} '{left.pattern}' has conflicting severities ({left.severity} vs {right.severity})",
                    [left.source_ref, right.source_ref],
                )

    return conflicts
