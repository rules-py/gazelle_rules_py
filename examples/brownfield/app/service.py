"""Order service closing the cycle with app.models and loading a string-configured formatter."""

from __future__ import annotations

import importlib

from app.models import Order, load_banner, load_defaults
from settings.config import FORMATTER


class OrderService:
    """Formats orders using the configured formatter."""

    name = "orders"


def format_order(order: Order) -> str:
    """Format an order using defaults, banner, and the dynamic formatter."""
    module_name, func_name = FORMATTER.rsplit(".", 1)
    formatter = getattr(importlib.import_module(module_name), func_name)
    defaults = load_defaults()
    banner = load_banner()
    return formatter(f"{banner}:{defaults['prefix']}:{order.order_id}")
