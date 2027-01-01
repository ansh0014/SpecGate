"""Neon PostgreSQL persistence for compiled contracts, conflicts, and transactional outbox."""

from __future__ import annotations

import json
import uuid
from datetime import datetime, timezone
from typing import Protocol

import psycopg2
from psycopg2.pool import ThreadedConnectionPool
from google.protobuf.timestamp_pb2 import Timestamp

from app.types.conflict import ContextConflict
from app.types.contract import ContextContract
from specgate.events.v1 import events_pb2

CONTRACT_EVENTS_TOPIC = "specgate.contract.events"
EVENT_SCHEMA_VERSION = 1


class ContractNotFoundError(Exception):
    """Raised when a contract or conflict cannot be found for the tenant."""


class ContractRepository(Protocol):
    def save_contract(
        self,
        tenant_id: str,
        contract: ContextContract,
        conflicts: list[ContextConflict],
    ) -> None: ...

    def get_contract(self, tenant_id: str, repository_id: str, contract_hash: str) -> ContextContract: ...

    def resolve_conflict(
        self,
        tenant_id: str,
        repository_id: str,
        conflict_id: str,
        resolution: str,
        resolved_by: str,
    ) -> str: ...

    def invalidate_contracts(self, tenant_id: str, repository_id: str, new_policy_revision: int) -> int: ...

    def close(self) -> None: ...


class PostgresContractStore:
    def __init__(self, database_url: str, min_conns: int = 2, max_conns: int = 10) -> None:
        self._pool = ThreadedConnectionPool(min_conns, max_conns, dsn=database_url)

    def close(self) -> None:
        self._pool.closeall()

    def save_contract(
        self,
        tenant_id: str,
        contract: ContextContract,
        conflicts: list[ContextConflict],
    ) -> None:
        payload_json = contract.model_dump_json(by_alias=True, exclude_none=True)
        conn = self._pool.getconn()
        try:
            with conn:
                with conn.cursor() as cur:
                    cur.execute(
                        """
                        INSERT INTO contracts (
                            tenant_id, repository_id, policy_revision, policy_tree_hash,
                            contract_hash, source_fingerprint, status, payload, compiled_at
                        ) VALUES (%s,%s,%s,%s,%s,%s,%s,%s::jsonb,%s)
                        RETURNING id::text
                        """,
                        (
                            tenant_id,
                            contract.repository_id,
                            contract.policy_revision,
                            contract.policy_tree_hash,
                            contract.contract_hash,
                            contract.source_fingerprint,
                            contract.status,
                            payload_json,
                            contract.compiled_at,
                        ),
                    )
                    contract_id = cur.fetchone()[0]

                    for conflict in conflicts:
                        cur.execute(
                            """
                            INSERT INTO conflicts (
                                tenant_id, repository_id, status, details, payload, created_at
                            ) VALUES (%s,%s,%s,%s,%s::jsonb,%s)
                            """,
                            (
                                tenant_id,
                                contract.repository_id,
                                conflict.status,
                                conflict.details,
                                conflict.model_dump_json(by_alias=True, exclude_none=True),
                                conflict.created_at,
                            ),
                        )

                    _write_contract_outbox(
                        cur,
                        event_type="ContractCompiled",
                        tenant_id=tenant_id,
                        repository_id=contract.repository_id,
                        aggregate_id=contract_id,
                        policy_revision=contract.policy_revision,
                        contract_hash=contract.contract_hash,
                        status=contract.status,
                    )
        finally:
            self._pool.putconn(conn)

    def get_contract(self, tenant_id: str, repository_id: str, contract_hash: str) -> ContextContract:
        conn = self._pool.getconn()
        try:
            with conn.cursor() as cur:
                cur.execute(
                    """
                    SELECT payload
                    FROM contracts
                    WHERE tenant_id = %s AND repository_id = %s AND contract_hash = %s
                    ORDER BY created_at DESC
                    LIMIT 1
                    """,
                    (tenant_id, repository_id, contract_hash),
                )
                row = cur.fetchone()
                if row is None:
                    raise ContractNotFoundError(f"contract {contract_hash} not found")
                raw = row[0] if isinstance(row[0], dict) else json.loads(row[0])
                return ContextContract.model_validate(raw)
        finally:
            self._pool.putconn(conn)

    def resolve_conflict(
        self,
        tenant_id: str,
        repository_id: str,
        conflict_id: str,
        resolution: str,
        resolved_by: str,
    ) -> str:
        conn = self._pool.getconn()
        try:
            with conn:
                with conn.cursor() as cur:
                    cur.execute(
                        """
                        UPDATE conflicts
                        SET status = 'RESOLVED', resolution = %s, resolved_by = %s, resolved_at = NOW()
                        WHERE id = %s AND tenant_id = %s AND repository_id = %s
                        RETURNING status
                        """,
                        (resolution, resolved_by, conflict_id, tenant_id, repository_id),
                    )
                    row = cur.fetchone()
                    if row is None:
                        raise ContractNotFoundError(f"conflict {conflict_id} not found")
                    return row[0]
        finally:
            self._pool.putconn(conn)

    def invalidate_contracts(self, tenant_id: str, repository_id: str, new_policy_revision: int) -> int:
        conn = self._pool.getconn()
        try:
            with conn:
                with conn.cursor() as cur:
                    cur.execute(
                        """
                        UPDATE contracts
                        SET status = 'STALE'
                        WHERE tenant_id = %s
                          AND repository_id = %s
                          AND policy_revision < %s
                          AND status <> 'STALE'
                        """,
                        (tenant_id, repository_id, new_policy_revision),
                    )
                    count = cur.rowcount
                    if count > 0:
                        _write_contract_outbox(
                            cur,
                            event_type="ContractInvalidated",
                            tenant_id=tenant_id,
                            repository_id=repository_id,
                            aggregate_id=repository_id,
                            policy_revision=new_policy_revision,
                            contract_hash="",
                            status="STALE",
                        )
                    return count
        finally:
            self._pool.putconn(conn)


def _write_contract_outbox(
    cur: psycopg2.extensions.cursor,
    event_type: str,
    tenant_id: str,
    repository_id: str,
    aggregate_id: str,
    policy_revision: int,
    contract_hash: str,
    status: str,
) -> None:
    event_id = str(uuid.uuid4())
    correlation_id = str(uuid.uuid4())
    occurred = Timestamp()
    occurred.FromDatetime(datetime.now(timezone.utc))

    inner = events_pb2.ContractEvent(
        repository_id=repository_id,
        contract_hash=contract_hash,
        policy_revision=policy_revision,
        status=status,
    ).SerializeToString()

    envelope = events_pb2.EventEnvelope(
        event_id=event_id,
        event_type=event_type,
        schema_version=EVENT_SCHEMA_VERSION,
        tenant_id=tenant_id,
        repository_id=repository_id,
        aggregate_type="contract",
        aggregate_id=aggregate_id,
        aggregate_revision=policy_revision,
        correlation_id=correlation_id,
        occurred_at=occurred,
        payload=inner,
    ).SerializeToString()

    cur.execute(
        """
        INSERT INTO outbox_events (
            event_id, event_type, schema_version, topic, partition_key,
            tenant_id, repository_id, aggregate_type, aggregate_id,
            aggregate_revision, correlation_id, traceparent, payload
        ) VALUES (%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s)
        """,
        (
            event_id,
            event_type,
            EVENT_SCHEMA_VERSION,
            CONTRACT_EVENTS_TOPIC,
            f"{tenant_id}:{repository_id}",
            tenant_id,
            repository_id,
            "contract",
            aggregate_id,
            policy_revision,
            correlation_id,
            "",
            psycopg2.Binary(envelope),
        ),
    )
