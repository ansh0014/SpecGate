async def save_contract(pool, tenant_id, contract, conflicts):
    async with pool.acquire() as connection, connection.transaction():
        await connection.execute(
            """INSERT INTO contracts (tenant_id, issue_key, contract_hash, source_fingerprint,
               status, payload, compiled_at) VALUES ($1,$2,$3,$4,$5,$6::jsonb,$7)""",
            tenant_id, contract.issue_key, contract.contract_hash, contract.source_fingerprint,
            contract.status, contract.model_dump_json(by_alias=True, exclude_none=True), contract.compiled_at,
        )
        for conflict in conflicts:
            await connection.execute(
                """INSERT INTO conflicts (tenant_id, issue_key, status, payload, created_at)
                   VALUES ($1,$2,$3,$4::jsonb,$5)""",
                tenant_id, conflict.issue_key, conflict.status,
                conflict.model_dump_json(by_alias=True, exclude_none=True), conflict.created_at,
            )

