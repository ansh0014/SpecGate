from fastapi import APIRouter, Request

from app.handlers.memory import ingest, query
from app.types.memory import MemorySearch, MemorySource

router = APIRouter(prefix="/memory")


@router.post("/ingest")
async def ingest_endpoint(request: Request, source: MemorySource):
    return await ingest(request, source)


@router.post("/search")
async def search_endpoint(request: Request, search: MemorySearch):
    return await query(request, search)

