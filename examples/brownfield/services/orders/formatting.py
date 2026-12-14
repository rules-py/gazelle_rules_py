"""Formatting private to the orders service."""


def money(cents: int) -> str:
    """Format an amount in cents as cents."""
    return f"{cents} cents"
