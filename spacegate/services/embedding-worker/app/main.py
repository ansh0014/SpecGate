"""Entrypoint for SpecGate Embedding Worker."""

from __future__ import annotations

import logging
import os
import signal
import sys
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT / "shared" / "python"))
sys.path.insert(0, str(ROOT / "shared" / "python" / "specgate_shared" / "gen"))

from app.embedder.client import HTTPEmbeddingClient
from app.indexer.worker import EmbeddingIndexer
from app.repo.store import PostgresChunkStore
from specgate_shared.config.settings import load_database_settings

DEFAULT_POLL_SECONDS = 5.0


def main() -> None:
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
    db_cfg = load_database_settings(".env")

    embedder = HTTPEmbeddingClient(
        base_url=os.getenv("EMBEDDING_BASE_URL", "https://api.openai.com/v1"),
        api_key=os.getenv("EMBEDDING_API_KEY", ""),
        model=os.getenv("EMBEDDING_MODEL", "text-embedding-3-small"),
        model_version=os.getenv("EMBEDDING_MODEL_VERSION", "text-embedding-3-small:v1"),
        expected_dim=int(os.getenv("EMBEDDING_DIM", "1536")),
    )
    store = PostgresChunkStore(db_cfg.url, min_conns=1, max_conns=db_cfg.max_conns)
    indexer = EmbeddingIndexer(store, embedder)

    running = True

    def _stop(*_: object) -> None:
        nonlocal running
        running = False

    signal.signal(signal.SIGINT, _stop)
    signal.signal(signal.SIGTERM, _stop)

    poll_seconds = float(os.getenv("EMBEDDING_POLL_SECONDS", str(DEFAULT_POLL_SECONDS)))
    logging.info("embedding-worker started (model_version=%s)", embedder.model_version)

    try:
        while running:
            results = indexer.run_once()
            for res in results:
                logging.info(
                    "indexed lesson=%s chunks=%d skipped=%d",
                    res.lesson_id,
                    res.indexed_chunks,
                    res.skipped_duplicates,
                )
            if not results:
                time.sleep(poll_seconds)
    finally:
        store.close()
        logging.info("embedding-worker stopped")


if __name__ == "__main__":
    main()
