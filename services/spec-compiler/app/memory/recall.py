from app.memory.embed import embed
from app.repo.memory import search


async def recall(pool, settings, request):
    (vector,) = await embed(settings, [request.query])
    return await search(pool, request.tenant_id, vector, request.limit)

