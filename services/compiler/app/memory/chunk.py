import tiktoken


def chunks(content: str, size: int = 400, overlap: int = 50) -> list[str]:
    if not 0 <= overlap < size:
        raise ValueError("chunk overlap must be smaller than chunk size")
    encoder = tiktoken.get_encoding("cl100k_base")
    tokens = encoder.encode_ordinary(content)
    result = []
    for start in range(0, len(tokens), size - overlap):
        result.append(encoder.decode(tokens[start:start + size]))
        if start + size >= len(tokens):
            break
    return result

