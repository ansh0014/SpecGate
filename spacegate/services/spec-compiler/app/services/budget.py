"""Configurable tiktoken-based contract budgeter with priority-preserving pruning."""

from __future__ import annotations

import json
import os

import tiktoken

from app.types.contract import ContextContract

DEFAULT_ENCODING = "cl100k_base"
APPROX_CHARS_PER_TOKEN = 4

_ENCODER = None
_ENCODER_LOADED = False


def _get_encoder():
    global _ENCODER, _ENCODER_LOADED
    if not _ENCODER_LOADED:
        _ENCODER_LOADED = True
        try:
            _ENCODER = tiktoken.get_encoding(DEFAULT_ENCODING)
        except Exception:
            _ENCODER = None
    return _ENCODER


def count_contract_tokens(contract: ContextContract) -> int:
    encoded = json.dumps(
        contract.model_dump(by_alias=True, mode="json", exclude_none=True),
        separators=(",", ":"),
        ensure_ascii=False,
    )
    encoder = _get_encoder()
    if encoder is not None:
        return len(encoder.encode(encoded))
    return max(1, (len(encoded) + APPROX_CHARS_PER_TOKEN - 1) // APPROX_CHARS_PER_TOKEN)


def configured_max_tokens(override: int | None = None) -> int:
    """Return configured token cap (0 disables pruning)."""
    if override is not None:
        return max(0, override)
    raw = os.getenv("CONTRACT_MAX_TOKENS", "0").strip()
    try:
        return max(0, int(raw))
    except ValueError:
        return 0


def prune_to_token_budget(contract: ContextContract, max_tokens: int | None = None) -> ContextContract:
    """Prune lower-priority fields to fit within max_tokens while never dropping CRITICAL rules or exceptions.

    Pruning order:
      1. Drop lowest-similarity advisory_lessons first.
      2. Strip rationale from WARNING rules.
      3. Drop WARNING rules (highest tier / least authoritative first).
    CRITICAL guardrails and active PolicyExceptions are NEVER dropped.
    """
    limit = configured_max_tokens(max_tokens)
    if limit <= 0 or count_contract_tokens(contract) <= limit:
        return contract

    pruned = contract.model_copy(deep=True)

    # 1. Drop lowest-similarity advisory lessons first
    pruned.advisory_lessons.sort(key=lambda lesson: lesson.similarity, reverse=True)
    while pruned.advisory_lessons and count_contract_tokens(pruned) > limit:
        pruned.advisory_lessons.pop()

    if count_contract_tokens(pruned) <= limit:
        return pruned

    # 2. Trim verbose rationale from WARNING rules
    for rule in pruned.guardrails:
        if rule.severity == "WARNING" and rule.rationale:
            rule.rationale = None
            if count_contract_tokens(pruned) <= limit:
                return pruned

    # 3. Drop WARNING rules (least authoritative tier first), never CRITICAL
    warning_indices = [
        idx
        for idx, rule in sorted(
            enumerate(pruned.guardrails),
            key=lambda item: (-item[1].source_tier, -item[0]),
        )
        if rule.severity == "WARNING"
    ]
    removed: set[int] = set()
    for idx in warning_indices:
        if count_contract_tokens(pruned) <= limit:
            break
        removed.add(idx)
        pruned.guardrails = [r for i, r in enumerate(pruned.guardrails) if i not in removed]

    return pruned


def check_budget(contract: ContextContract, max_bytes: int = 24_000) -> None:
    encoded = json.dumps(contract.model_dump(by_alias=True, mode="json"), separators=(",", ":")).encode()
    if len(encoded) > max_bytes:
        raise ValueError("compiled contract exceeds the maximum payload budget")
