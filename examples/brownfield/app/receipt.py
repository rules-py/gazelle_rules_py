"""Receipt rendering backed by the legacy area, reached through a resolve directive."""

import receipts


def render(total: str) -> str:
    """Render the receipt for a total."""
    return receipts.receipt(total)
