from pydantic import BaseModel, Field


class Conflict(BaseModel):
    id: str
    issue_key: str = Field(alias="issueKey")
    details: str
    status: str = "OPEN"
    source_refs: list[str] = Field(alias="sourceRefs")
    created_at: str = Field(alias="createdAt")
