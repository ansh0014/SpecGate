from typing import Any, Literal

from pydantic import BaseModel, ConfigDict, Field

SourceType = Literal["ADR", "INCIDENT", "JIRA_COMMENT", "VIOLATION"]


class MemorySource(BaseModel):
    model_config = ConfigDict(populate_by_name=True, extra="forbid")
    tenant_id: str = Field(alias="tenantId", min_length=1)
    source_type: SourceType = Field(alias="sourceType")
    source_ref: str = Field(alias="sourceRef", min_length=1)
    content: str = Field(min_length=1, max_length=100_000)
    metadata: dict[str, Any] = Field(default_factory=dict)


class MemoryChunk(MemorySource):
    chunk_index: int = Field(alias="chunkIndex", ge=0)


class MemorySearch(BaseModel):
    model_config = ConfigDict(populate_by_name=True, extra="forbid")
    tenant_id: str = Field(alias="tenantId", min_length=1)
    query: str = Field(min_length=1, max_length=10_000)
    limit: int = Field(default=5, ge=1, le=50)

