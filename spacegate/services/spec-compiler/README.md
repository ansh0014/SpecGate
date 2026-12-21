# `services/compiler/` — Context Compiler, Embeddings & Long-Term Memory (Python)

## What This Service Does
`services/compiler/` is the **Python / FastAPI intelligence and long-term memory service**:
- **Two-Stage Context Compiler:** Parses Jira ADF, Comments, Changelog, Confluence ADRs, and linked JSM incidents into structured `guardrails[]` and `acceptanceCriteria[]`, resolves collisions via the **4-Tier Authority & Recency Hierarchy**, stamps a SHA-256 `contractHash`, and enforces the **1,500-token budget**.
- **Long-Term Memory (`app/memory/` + `pgvector`):** Chunks and embeds historical Confluence ADRs, JSM postmortems, and past recurring guardrail violations into PostgreSQL `pgvector` so new tickets automatically recall relevant organizational constraints.

## Folder Breakdown
- `app/main.py` — FastAPI app & lifespan (async Postgres/`pgvector` pool).
- `app/config/settings.py` — Pydantic v2 Settings (DB DSN, embedding provider, token ceiling).
- `app/routes/` — `compile.py` (`/v1/compile`), `memory.py` (`/v1/memory/ingest`, `/v1/memory/search`), `health.py`.
- `app/handlers/` — Thin route controllers delegating to services & memory pipeline.
- `app/services/` — `adf.py` (ADF extraction), `resolver.py` (4-tier conflict resolution), `budget.py` (1,500-token cap).
- `app/memory/` — `chunk.py`, `embed.py`, `index.py` (upsert into `pgvector`), `recall.py` (cosine similarity + metadata recall).
- `app/repo/` — `db.py`, `contract.py`, `memory.py` (async SQL queries).
- `app/types/` — Pydantic v2 models (`contract.py`, `conflict.py`, `memory.py`) matching `shared/schemas/`.
- `tests/` — `test_compile.py`, `test_memory.py`.

---

## Boilerplate

### `app/main.py`
```python
from fastapi import FastAPI
from app.routes import compile, health, memory

app = FastAPI(title="SpecGate Compiler & Memory Service", version="0.1.0")

app.include_router(health.router)
app.include_router(compile.router, prefix="/v1")
app.include_router(memory.router, prefix="/v1")
```

### `app/types/contract.py`
```python
from datetime import datetime
from typing import Literal
from pydantic import BaseModel, Field

class GuardrailRule(BaseModel):
    id: str
    type: Literal[
        "FORBID_IMPORT", "FORBID_PATTERN", "REQUIRE_PATH",
        "REQUIRE_TEST", "ALLOWED_DIRS", "FORBID_CONFIG"
    ]
    pattern: str
    severity: Literal["CRITICAL", "WARNING"] = "CRITICAL"
    source_tier: int = Field(ge=1, le=4, alias="sourceTier")
    source_ref: str = Field(alias="sourceRef")
    rationale: str | None = None

class ContextContract(BaseModel):
    issue_key: str = Field(alias="issueKey")
    contract_hash: str = Field(alias="contractHash")
    status: Literal["READY", "STALE", "CONFLICT_PENDING"]
    guardrails: list[GuardrailRule] = []
    compiled_at: datetime = Field(alias="compiledAt")
```

### `app/memory/recall.py`
```python
async def search_long_term_memory(pool, query_embedding: list[float], tenant_id: str, limit: int = 5):
    sql = """
        SELECT id, source_type, source_ref, content,
               1 - (embedding <=> $1::vector) AS similarity
        FROM memory_chunks
        WHERE tenant_id = $2
        ORDER BY embedding <=> $1::vector
        LIMIT $3;
    """
    async with pool.acquire() as conn:
        return await conn.fetch(sql, query_embedding, tenant_id, limit)
```

### `Dockerfile`
```dockerfile
FROM python:3.12-slim
WORKDIR /app
COPY pyproject.toml ./
RUN pip install --no-cache-dir .
COPY app ./app
EXPOSE 8082
CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8082"]
```
