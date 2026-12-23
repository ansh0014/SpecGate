import os
from pathlib import Path

from pydantic import BaseModel, Field


def load_dotenv(path: str | Path = ".env") -> None:
    """Load KEY=VALUE pairs from a .env file without overriding existing env vars."""
    env_file = Path(path)
    if not env_file.is_file():
        return
    for raw_line in env_file.read_text(encoding="utf-8").splitlines():
        line = raw_line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        key, value = line.split("=", 1)
        key = key.strip()
        cleaned = value.strip().strip('"').strip("'")
        if key and key not in os.environ:
            os.environ[key] = cleaned


class DatabaseSettings(BaseModel):
    url: str = Field(min_length=1)
    max_conns: int = Field(default=10, ge=1, le=100)
    min_conns: int = Field(default=2, ge=0, le=100)


def load_database_settings(dotenv_path: str | Path = ".env") -> DatabaseSettings:
    load_dotenv(dotenv_path)
    url = os.getenv("DATABASE_URL", "").strip()
    if not url:
        raise ValueError("DATABASE_URL is required")

    return DatabaseSettings(
        url=url,
        max_conns=int(os.getenv("PG_MAX_CONNS", "10")),
        min_conns=int(os.getenv("PG_MIN_CONNS", "2")),
    )
