"""Run by a hand-written py_test instead of a generated py_pytest_test."""

from app.manual import totals

assert totals.double(2) == 4
