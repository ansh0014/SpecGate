import hashlib
import json
import re
from dataclasses import dataclass

from app.types.contract import AcceptanceCriterion, GuardrailRule, Source


def _as_text(content: str | dict) -> str:
    return content if isinstance(content, str) else json.dumps(content, sort_keys=True)


RULE = re.compile(r"^(FORBID_IMPORT|FORBID_PATTERN|REQUIRE_PATH|REQUIRE_TEST|ALLOWED_DIRS|FORBID_CONFIG):\s*(.+)$", re.I)
AC = re.compile(r"^(?:AC|ACCEPTANCE):\s*(.+)$", re.I)


@dataclass
class Extraction:
    rules: list[GuardrailRule]
    criteria: list[AcceptanceCriterion]
    source_fingerprint: str


def extract(sources: list[Source]) -> Extraction:
    """Accept only explicit directives as executable constraints."""
    ordered = sorted(sources, key=lambda s: (s.tier, -s.updated_at.timestamp(), s.ref))
    normalized = [
        {"ref": s.ref, "tier": s.tier, "updatedAt": s.updated_at.isoformat(), "content": _as_text(s.content)}
        for s in ordered
    ]
    raw = json.dumps(normalized, sort_keys=True, separators=(",", ":"), ensure_ascii=False)
    fingerprint = hashlib.sha256(raw.encode()).hexdigest()
    rules: list[GuardrailRule] = []
    criteria: list[AcceptanceCriterion] = []
    seen_rules: set[tuple[str, str]] = set()
    seen_criteria: set[str] = set()
    for source in ordered:
        for line in _as_text(source.content).splitlines():
            line = line.strip()
            match = RULE.match(line)
            if match:
                kind, pattern = match.group(1).upper(), match.group(2).strip()
                key = (kind, pattern)
                if key not in seen_rules:
                    seen_rules.add(key)
                    rule_id = hashlib.sha256(f"{kind}:{pattern}".encode()).hexdigest()[:12]
                    rules.append(GuardrailRule(id=rule_id, type=kind, pattern=pattern, sourceTier=source.tier, sourceRef=source.ref))
                continue
            match = AC.match(line)
            if match:
                description = match.group(1).strip()
                if description not in seen_criteria:
                    seen_criteria.add(description)
                    criterion_id = hashlib.sha256(description.encode()).hexdigest()[:12]
                    criteria.append(AcceptanceCriterion(id=criterion_id, description=description, sourceRef=source.ref))
    return Extraction(rules, criteria, fingerprint)
