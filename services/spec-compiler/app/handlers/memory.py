from fastapi import HTTPException, Request

from app.memory.embed import EmbeddingUnavailable
from app.memory.index import index_source
from app.memory.recall import recall


async def memory_operation(operation, request: Request, payload):
    if request.app.state.pool is None:
        raise HTTPException(503, "Database is not configured")
    if request.headers.get("X-Tenant-Id") != payload.tenant_id:
        raise HTTPException(403, "Tenant mismatch")
    try:
        return await operation(request.app.state.pool, request.app.state.settings, payload)
    except EmbeddingUnavailable as error:
        raise HTTPException(503, str(error)) from error


async def ingest(request, source):
    return {"chunksIndexed": await memory_operation(index_source, request, source)}


async def query(request, search):
    return {"matches": await memory_operation(recall, request, search)}

