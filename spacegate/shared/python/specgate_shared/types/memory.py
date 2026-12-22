from typing import Any, Literal

from pydantic import BaseModel, ConfigDict, Field

SourceType = Literal["ADR", "INCIDENT", "LESSON", "VIOLATION"]
MemoryStatus = Literal["DRAFT", "APPROVED", "DEPRECATED"]


class MemorySource(BaseModel):
    model_config = ConfigDict(populate_by_name=True, extra="forbid")
    tenant_id: str = Field(alias="tenantId", min_length=1)
    repository_id: str = Field(alias="repositoryId", min_length=1)
    source_type: SourceType = Field(alias="sourceType")
    source_ref: str = Field(alias="sourceRef", min_length=1)
    status: MemoryStatus = "DRAFT"
    applies_to: list[str] = Field(default_factory=list, alias="appliesTo")
    content: str = Field(min_length=1, max_length=100_000)
    metadata: dict[str, Any] = Field(default_factory=dict)


class MemoryChunk(MemorySource):
    chunk_index: int = Field(alias="chunkIndex", ge=0)
    content_sha256: str = Field(alias="contentSha256", min_length=64, max_length=64)
    embedding_model_version: str = Field(alias="embeddingModelVersion", min_length=1)


class MemorySearch(BaseModel):
    model_config = ConfigDict(populate_by_name=True, extra="forbid")
    tenant_id: str = Field(alias="tenantId", min_length=1)
    repository_id: str | None = Field(default=None, alias="repositoryId")
    query: str = Field(min_length=1, max_length=10_000)
    limit: int = Field(default=5, ge=1, le=50)
