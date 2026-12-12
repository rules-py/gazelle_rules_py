"""Domain models with a TYPE_CHECKING import, a deferred cycle, and __file__ data."""

from __future__ import annotations

import json
import os
from dataclasses import dataclass
from typing import TYPE_CHECKING

if TYPE_CHECKING:
    from app.service import OrderService


@dataclass
class Order:
    """Represents a single order."""

    order_id: str

    def summary(self) -> str:
        """Render a summary using a deferred import from app.service."""
        from app.service import format_order

        return format_order(self)

    def bind(self, service: OrderService) -> str:
        """Return a description referencing the service."""
        return f"{service.name}:{self.order_id}"


def load_defaults() -> dict[str, str]:
    """Load package-local JSON data via __file__."""
    path = os.path.join(os.path.dirname(__file__), "defaults.json")
    with open(path, encoding="utf-8") as fh:
        return json.load(fh)


def load_banner() -> str:
    """Load cross-package text data via __file__."""
    path = os.path.join(os.path.dirname(__file__), "../shared/templates/banner.txt")
    with open(path, encoding="utf-8") as fh:
        return fh.read().strip()
