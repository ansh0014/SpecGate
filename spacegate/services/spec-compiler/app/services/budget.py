import json

from app.types.contract import ContextContract


def check_budget(contract: ContextContract, max_bytes: int = 24_000) -> None:
    encoded = json.dumps(contract.model_dump(by_alias=True, mode="json"), separators=(",", ":")).encode()
    if len(encoded) > max_bytes:
        raise ValueError("compiled contract exceeds the maximum payload budget")
