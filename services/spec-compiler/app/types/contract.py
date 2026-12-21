from datetime import datetime
from typing import Literal

from pydantic import BaseModel, Field


RuleType = Literal[
    "FORBID_IMPORT", "FORBID_PATTERN", "REQUIRE_PATH", "REQUIRE_TEST",
    "ALLOWED_DIRS", "FORBID_CONFIG",
]


class GuardrailRule(BaseModel):
    id: str
    type: RuleType
    pattern: str
    severity: Literal["CRITICAL", "WARNING"] = "CRITICAL"
    source_tier: int = Field(ge=1, le=4, alias="sourceTier")
    source_ref: str = Field(alias="sourceRef")
    rationale: str | None = None


class AcceptanceCriterion(BaseModel):
    id: str
    description: str
    source_ref: str | None = Field(default=None, alias="sourceRef")


class ContextContract(BaseModel):
    issue_key: str = Field(alias="issueKey")
    contract_hash: str = Field(alias="contractHash")
    source_fingerprint: str = Field(alias="sourceFingerprint")
    status: Literal["READY", "STALE", "CONFLICT_PENDING"]
    guardrails: list[GuardrailRule]
    acceptance_criteria: list[AcceptanceCriterion] = Field(alias="acceptanceCriteria")
    compiled_at: datetime = Field(alias="compiledAt")


class Source(BaseModel):
    ref: str
    tier: int = Field(ge=1, le=4)
    updated_at: datetime = Field(alias="updatedAt")
    content: str | dict


class CompileRequest(BaseModel):
    issue_key: str = Field(alias="issueKey")
    sources: list[Source]
