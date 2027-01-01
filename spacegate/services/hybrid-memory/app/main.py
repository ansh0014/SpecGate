"""Entrypoint for SpecGate Hybrid Engineering Memory gRPC service."""

from __future__ import annotations

import logging
import os
import signal
import sys
from pathlib import Path

import httpx

ROOT = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT / "shared" / "python"))
sys.path.insert(0, str(ROOT / "shared" / "python" / "specgate_shared" / "gen"))

from app.grpc.server import build_grpc_server
from app.repo.store import PostgresMemoryStore
from specgate_shared.config.settings import load_database_settings

DEFAULT_GRPC_PORT = "9085"
DEFAULT_EMBEDDING_TIMEOUT = 10.0


class HTTPQueryEmbedder:
    """Calls any OpenAI-compatible embeddings API (Gemini, OpenAI, Ollama) to embed search queries."""

    def __init__(self, base_url: str, api_key: str, model: str) -> None:
        self._endpoint = base_url.rstrip("/") + "/embeddings"
        self._api_key = api_key
        self._model = model

    def embed_query(self, text: str) -> list[float]:
        headers = {"Content-Type": "application/json"}
        if self._api_key:
            headers["Authorization"] = f"Bearer {self._api_key}"

        response = httpx.post(
            self._endpoint,
            json={"model": self._model, "input": text},
            headers=headers,
            timeout=DEFAULT_EMBEDDING_TIMEOUT,
        )
        response.raise_for_status()
        data = response.json()["data"]
        return [float(x) for x in data[0]["embedding"]]


def main() -> None:
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
    db_cfg = load_database_settings(".env")

    base_url = os.getenv("EMBEDDING_BASE_URL", "https://api.openai.com/v1")
    api_key = os.getenv("EMBEDDING_API_KEY", "")
    model = os.getenv("EMBEDDING_MODEL", "text-embedding-3-small")
    port = os.getenv("HYBRID_MEMORY_GRPC_PORT", DEFAULT_GRPC_PORT)

    store = PostgresMemoryStore(db_cfg.url, min_conns=db_cfg.min_conns, max_conns=db_cfg.max_conns)
    embedder = HTTPQueryEmbedder(base_url=base_url, api_key=api_key, model=model)
    server = build_grpc_server(store, embedder)
    server.add_insecure_port(f"[::]:{port}")
    server.start()
    logging.info("hybrid-memory gRPC listening on :%s", port)

    def _shutdown(*_: object) -> None:
        logging.info("shutting down hybrid-memory...")
        server.stop(grace=5)
        store.close()

    signal.signal(signal.SIGINT, _shutdown)
    signal.signal(signal.SIGTERM, _shutdown)
    server.wait_for_termination()


if __name__ == "__main__":
    main()
