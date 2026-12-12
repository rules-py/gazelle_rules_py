"""Notification helper patched by tests via mock.patch."""


def send(message: str) -> str:
    """Send a notification message."""
    return f"sent:{message}"
