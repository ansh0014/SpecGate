"""Pluggable HTTP embedding client supporting OpenAI, Gemini OpenAI-compat, and Ollama."""

from __future__ import annotations

import time
from typing import Protocol

import httpx

DEFAULT_TIMEOUT_SECONDS = 15.0
MAX_RETRIES = 3
RETRYABLE_STATUS_CODES = {429, 500, 502, 503, 504}


class EmbeddingClient(Protocol):
    @property
    def model_version(self) -> str: ...

    def embed_batch(self, texts: list[str]) -> list[list[float]]: ...


class HTTPEmbeddingClient:
    """OpenAI-compatible /embeddings client with bounded retries and dimension validation."""

    def __init__(
        self,
        base_url: str,
        api_key: str,
        model: str,
        model_version: str,
        expected_dim: int = 1536,
        timeout_seconds: float = DEFAULT_TIMEOUT_SECONDS,
    ) -> None:
        self._endpoint = base_url.rstrip("/") + "/embeddings"
        self._api_key = api_key
        self._model = model
        self._model_version = model_version
        self._expected_dim = expected_dim
        self._timeout = timeout_seconds

    @property
    def model_version(self) -> str:
        return self._model_version

    def embed_batch(self, texts: list[str]) -> list[list[float]]:
        if not texts:
            return []

        headers = {"Content-Type": "application/json"}
        if self._api_key:
            headers["Authorization"] = f"Bearer {self._api_key}"

        payload = {"model": self._model, "input": texts}
        last_error: Exception | None = None

        for attempt in range(MAX_RETRIES):
            try:
                response = httpx.post(self._endpoint, json=payload, headers=headers, timeout=self._timeout)
                if response.status_code in RETRYABLE_STATUS_CODES and attempt < MAX_RETRIES - 1:
                    time.sleep(0.5 * (2**attempt))
                    continue
                response.raise_for_status()
                items = sorted(response.json()["data"], key=lambda item: item["index"])
                vectors = [[float(v) for v in item["embedding"]] for item in items]
                for vec in vectors:
                    if self._expected_dim > 0 and len(vec) != self._expected_dim:
                        raise ValueError(
                            f"embedding dimension mismatch: expected {self._expected_dim}, got {len(vec)}"
                        )
                return vectors
            except Exception as exc:
                last_error = exc
                if attempt < MAX_RETRIES - 1:
                    time.sleep(0.5 * (2**attempt))

        raise RuntimeError(f"embedding request failed after {MAX_RETRIES} attempts: {last_error}") from last_error
