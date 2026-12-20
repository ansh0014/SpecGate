from app.memory.chunk import chunks
from app.memory.embed import embed
from app.repo.memory import replace_chunks


async def index_source(pool, settings, source):
    pieces = chunks(source.content)
    vectors = []
    for start in range(0, len(pieces), 32):
        vectors.extend(await embed(settings, pieces[start:start + 32]))
    await replace_chunks(pool, source, pieces, vectors)
    return len(pieces)

