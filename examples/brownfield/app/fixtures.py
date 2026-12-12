"""Pytest fixtures loaded through pytest_plugins in conftest.py."""

import pytest


@pytest.fixture
def sample_order_id() -> str:
    """Provide a deterministic order identifier."""
    return "ORD-42"
