from contextlib import asynccontextmanager

from fastapi import FastAPI

from app.config.settings import Settings
from app.repo.db import open_pool
from app.routes import compile, health, memory


@asynccontextmanager
async def lifespan(app: FastAPI):
    settings = Settings()
    dsn = settings.database_url or settings.postgres_dsn
    app.state.settings = settings
    app.state.pool = await open_pool(dsn) if dsn else None
    try:
        yield
    finally:
        if app.state.pool is not None:
            await app.state.pool.close()


app = FastAPI(title="SpecGate Compiler", version="0.1.0", lifespan=lifespan)
app.include_router(health.router)
app.include_router(compile.router, prefix="/v1")
app.include_router(memory.router, prefix="/v1")

