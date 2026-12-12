"""End-to-end test covering all brownfield patterns."""

import importlib
from unittest import mock

from app.models import Order


def test_cycle_settings_data_and_fixture(sample_order_id: str) -> None:
    """Verify deferred cycle, string settings, __file__ data, ancestor inits, and pytest_plugins."""
    app_pkg = importlib.import_module("app")
    sub_pkg = importlib.import_module("app.sub")
    assert app_pkg.APP_MARKER == "app_init_loaded"
    assert sub_pkg.SUB_MARKER == "sub_init_loaded"
    order = Order(order_id=sample_order_id)
    assert order.summary() == "[BROWNFIELD:order:ORD-42]"


def test_mock_patch_without_direct_import() -> None:
    """Verify mock.patch target is added as a dependency without importing app.notifier."""
    with mock.patch("app.notifier.send", return_value="patched") as patched:
        notifier = importlib.import_module("app.notifier")
        assert notifier.send("hello") == "patched"
        patched.assert_called_once_with("hello")
