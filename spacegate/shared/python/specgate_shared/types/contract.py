from datetime import datetime
from typing import Any, Literal

from pydantic import BaseModel, ConfigDict, Field

RuleType = Literal[
    "FORBID_IMPORT",
    "FORBID_PATTERN",
    "FORBID_CONFIG",
    "FORBID_PATH",
    "REQUIRE_PATH",
    "REQUIRE_TEST",
    "ALLOWED_DIRS",
]


class GuardrailRule(BaseModel):
    model_config = ConfigDict(populate_by_name=True, extra="forbid")
    id: str = Field(min_length=1)
    type: RuleType
    pattern: str = Field(min_length=1)
    severity: Literal["CRITICAL", "WARNING"] = "CRITICAL"
    source_tier: int = Field(ge=1, le=4, alias="sourceTier")
    source_ref: str = Field(min_length=1, alias="sourceRef")
    rationale: str | None = None


class PolicyException(BaseModel):
    model_config = ConfigDict(populate_by_name=True, extra="forbid")
    id: str = Field(min_length=1)
    rule_id: str = Field(min_length=1, alias="ruleId")
    path_glob: str = Field(min_length=1, alias="pathGlob")
    reason: str = Field(min_length=1)
    approved_by: str = Field(min_length=1, alias="approvedBy")
    expires_at: datetime = Field(alias="expiresAt")


class AcceptanceCriterion(BaseModel):
    model_config = ConfigDict(populate_by_name=True, extra="forbid")
    id: str = Field(min_length=1)
    description: str = Field(min_length=1)
    source_ref: str | None = Field(default=None, alias="sourceRef")


class AdvisoryLesson(BaseModel):
    model_config = ConfigDict(populate_by_name=True, extra="forbid")
    id: str = Field(min_length=1)
    source_ref: str = Field(min_length=1, alias="sourceRef")
    summary: str = Field(min_length=1)
    similarity: float | None = Field(default=None, ge=0.0, le=1.0)


class Source(BaseModel):
    model_config = ConfigDict(populate_by_name=True, extra="forbid")
    ref: str = Field(min_length=1)
    tier: int = Field(ge=1, le=4)
    updated_at: datetime = Field(alias="updatedAt")
    content: str | dict[str, Any]


class CompileRequest(BaseModel):
    model_config = ConfigDict(populate_by_name=True, extra="forbid")
    tenant_id: str = Field(min_length=1, alias="tenantId")
    repository_id: str = Field(min_length=1, alias="repositoryId")
    scope: list[str] = Field(default_factory=list)
    policy_revision: int = Field(default=1, ge=1, alias="policyRevision")
    policy_tree_hash: str = Field(min_length=40, max_length=64, alias="policyTreeHash")
    sources: list[Source]


class ContextContract(BaseModel):
    model_config = ConfigDict(populate_by_name=True, extra="forbid")
    tenant_id: str = Field(min_length=1, alias="tenantId")
    repository_id: str = Field(min_length=1, alias="repositoryId")
    scope: list[str] = Field(default_factory=list)
    policy_revision: int = Field(ge=1, alias="policyRevision")
    policy_tree_hash: str = Field(min_length=40, max_length=64, alias="policyTreeHash")
    contract_hash: str = Field(min_length=64, max_length=64, alias="contractHash")
    source_fingerprint: str = Field(min_length=64, max_length=64, alias="sourceFingerprint")
    status: Literal["READY", "STALE", "CONFLICT_PENDING"]
    guardrails: list[GuardrailRule] = Field(default_factory=list)
    exceptions: list[PolicyException] = Field(default_factory=list)
    acceptance_criteria: list[AcceptanceCriterion] = Field(default_factory=list, alias="acceptanceCriteria")
    advisory_lessons: list[AdvisoryLesson] = Field(default_factory=list, alias="advisoryLessons")
    advisory_degraded: bool = Field(default=False, alias="advisoryDegraded")
    compiled_at: datetime = Field(alias="compiledAt")
