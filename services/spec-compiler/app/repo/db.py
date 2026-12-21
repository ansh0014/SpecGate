import asyncpg
from pgvector.asyncpg import register_vector


async def open_pool(dsn: str) -> asyncpg.Pool:
    return await asyncpg.create_pool(dsn, min_size=1, max_size=5, init=register_vector, command_timeout=10)

