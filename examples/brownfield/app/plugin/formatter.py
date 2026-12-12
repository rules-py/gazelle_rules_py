"""Formatter loaded only through a dotted string in settings/config.py."""


def format_msg(text: str) -> str:
    """Wrap text in brackets."""
    return f"[{text}]"
