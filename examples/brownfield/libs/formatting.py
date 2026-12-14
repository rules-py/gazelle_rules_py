"""Formatting shared by every service."""


def money(cents: int) -> str:
    """Format an amount in cents as dollars."""
    return f"${cents / 100:.2f}"
