import json


async def replace_chunks(pool, source, chunks, vectors):
    key = (source.tenant_id, source.source_type, source.source_ref)
    async with pool.acquire() as connection, connection.transaction():
        await connection.execute("SELECT pg_advisory_xact_lock(hashtextextended($1,0))", json.dumps(key))
        await connection.executemany(
            """INSERT INTO memory_chunks (tenant_id, source_type, source_ref, chunk_index,
               content, metadata, embedding) VALUES ($1,$2,$3,$4,$5,$6::jsonb,$7)
               ON CONFLICT ON CONSTRAINT memory_chunk_identity DO UPDATE SET
               content=excluded.content, metadata=excluded.metadata, embedding=excluded.embedding""",
            [(*key, index, chunk, json.dumps(source.metadata), vector)
             for index, (chunk, vector) in enumerate(zip(chunks, vectors, strict=True))],
        )
        await connection.execute(
            """DELETE FROM memory_chunks WHERE tenant_id=$1 AND source_type=$2 AND source_ref=$3
               AND chunk_index >= $4""", *key, len(chunks),
        )


async def search(pool, tenant_id, vector, limit):
    rows = await pool.fetch(
        """SELECT source_type AS "sourceType", source_ref AS "sourceRef",
           chunk_index AS "chunkIndex", content, metadata, 1 - (embedding <=> $2) AS similarity
           FROM memory_chunks WHERE tenant_id=$1 ORDER BY embedding <=> $2 LIMIT $3""",
        tenant_id, vector, limit,
    )
    return [{**dict(row), "tenantId": tenant_id, "metadata": json.loads(row["metadata"])} for row in rows]

