import json

from app.types.contract import ContextContract


def check_budget(contract: ContextContract, max_bytes: int = 24_000) -> None:
    # Byte size protects Jira's 32 KB entity-property limit. Token budgeting
    # remains a separate UI/client responsibility until a tokenizer is chosen.
    encoded = json.dumps(contract.model_dump(by_alias=True, mode="json"), separators=(",", ":")).encode()
    if len(encoded) > max_bytes:
        raise ValueError("compiled contract exceeds the Jira property budget")
