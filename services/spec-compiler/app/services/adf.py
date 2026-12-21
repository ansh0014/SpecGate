def extract_text(content: str | dict) -> str:
    """Flatten ADF text nodes without interpreting prose as enforceable rules."""
    if isinstance(content, str):
        return content
    lines: list[str] = []

    def visit(node: object) -> None:
        if isinstance(node, dict):
            if node.get("type") == "text" and isinstance(node.get("text"), str):
                lines.append(node["text"])
            for child in node.get("content", []):
                visit(child)
            if node.get("type") in {"paragraph", "heading", "listItem", "tableRow"}:
                lines.append("\n")
        elif isinstance(node, list):
            for child in node:
                visit(child)

    visit(content)
    return "".join(lines)
