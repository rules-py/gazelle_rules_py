"""Invoice totals, formatted by the shared formatting module."""

import formatting


def total(cents: int) -> str:
    """Format an invoice total."""
    return formatting.money(cents)
