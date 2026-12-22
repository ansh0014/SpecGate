from datetime import datetime
from typing import Literal

from pydantic import BaseModel, ConfigDict, Field


class ContextConflict(BaseModel):
    model_config = ConfigDict(populate_by_name=True, extra="forbid")
    id: str = Field(min_length=1)
    tenant_id: str = Field(min_length=1, alias="tenantId")
    repository_id: str = Field(min_length=1, alias="repositoryId")
    details: str = Field(min_length=1)
    status: Literal["OPEN", "RESOLVED"] = "OPEN"
    source_refs: list[str] = Field(default_factory=list, alias="sourceRefs")
    resolution: str | None = None
    resolved_by: str | None = Field(default=None, alias="resolvedBy")
    created_at: datetime = Field(alias="createdAt")
    resolved_at: datetime | None = Field(default=None, alias="resolvedAt")
