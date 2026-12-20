# PostgreSQL and pgvector migrations

Run the `up` files in numeric order against the SpecGate database. Run the `down` files in reverse order only when intentionally removing SpecGate data. These files define the PostgreSQL audit and long-term memory store; Forge keeps the current contract, scorecard, and conflict state in Jira issue entity properties for the workflow validator.

| Migration | Database objects |
|---|---|
| `001_vec` | Enables `vector` and `pgcrypto`. The down migration removes `vector` after the memory table has been dropped; it leaves `pgcrypto` available to other database users. |
| `002_spec` | `contracts`, `scorecards`, and `conflicts`, scoped by `tenant_id` and `issue_key`. The full contract, scorecard, or conflict record is stored in `payload`; columns needed for lookup and audit are also exposed directly. |
| `003_mem` | `memory_chunks` with `vector(1536)` embeddings, cosine HNSW search, and a unique `(tenant_id, source_type, source_ref, chunk_index)` key for chunk upserts. |

`contracts` records `contract_hash`, the fingerprint of the Atlassian sources used to compile it, status, and compilation time. `scorecards` records the contract and diff hashes, commit SHA, optional PR URL, verdict, engine, counts, and verification time. `conflicts` records open and resolved contradictions. Keep the full `payload` synchronized with these indexed columns in repository code.

The latest contract or scorecard for an issue is selected by `created_at DESC, id DESC`. On drift, the application must mark the current contract `STALE` and invalidate the current passing scorecard in Jira; PostgreSQL retains the audit history. A passing scorecard must be checked against the current contract hash and current commit before it can authorize a transition.

The embedding dimension is fixed at 1536. The embedding provider and model must produce vectors of that dimension. Use `ON CONFLICT ON CONSTRAINT memory_chunk_identity DO UPDATE` when re-indexing a source chunk.
