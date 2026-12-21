from fastapi import APIRouter, Request
from fastapi.responses import JSONResponse
import asyncpg

router = APIRouter()


@router.get("/health")
async def health(request: Request):
    pool = request.app.state.pool
    if pool is None:
        return {"status": "ok", "database": "disabled"}
    try:
        await pool.fetchval("SELECT 1 FROM memory_chunks LIMIT 1", timeout=2)
    except (TimeoutError, asyncpg.PostgresError, OSError):
        return JSONResponse({"status": "unavailable", "database": "unavailable"}, status_code=503)
    return {"status": "ok", "database": "ready"}

