"""The billing service imports the shared formatting, not the one of the orders service."""

from invoices.views import total


def test_total_uses_the_shared_formatting() -> None:
    """A sibling service root must not shadow a shared root."""
    assert total(1250) == "$12.50"
