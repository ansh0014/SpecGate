import math

import httpx

from app.config.settings import Settings


class EmbeddingUnavailable(RuntimeError):
    pass


async def embed(settings: Settings, values: list[str]) -> list[list[float]]:
    if not settings.embedding_api_key:
        raise EmbeddingUnavailable("EMBEDDING_API_KEY is required for memory operations")
    try:
        async with httpx.AsyncClient(timeout=12) as client:
            response = await client.post(
                settings.embedding_base_url.rstrip("/") + "/embeddings",
                headers={"Authorization": f"Bearer {settings.embedding_api_key}"},
                json={"model": settings.embedding_model, "input": values},
            )
            response.raise_for_status()
        rows = sorted(response.json()["data"], key=lambda row: row["index"])
        vectors = [row["embedding"] for row in rows]
        if [row["index"] for row in rows] != list(range(len(values))) or any(
            len(vector) != 1536 or not all(math.isfinite(v) for v in vector) or not any(vector)
            for vector in vectors
        ):
            raise ValueError("Invalid embedding response")
        return vectors
    except (httpx.HTTPError, KeyError, ValueError, TypeError) as error:
        raise EmbeddingUnavailable("Embedding provider failed or returned an invalid vector") from error

