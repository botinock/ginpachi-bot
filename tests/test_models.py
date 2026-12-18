import time

from db.models import ROLE_LIMITS, Chat, User, UserRole


def test_user_default_timestamps_are_per_instance() -> None:
    u1 = User(user_id=1, username="alice")
    time.sleep(0.01)
    u2 = User(user_id=2, username="bob")
    assert u1.created_at < u2.created_at
    assert u1.updated_at < u2.updated_at


def test_chat_default_timestamps_are_per_instance() -> None:
    c1 = Chat(chat_id=-1001, chat_name="group1")
    time.sleep(0.01)
    c2 = Chat(chat_id=-1002, chat_name="group2")
    assert c1.created_at < c2.created_at


def test_user_daily_limit_matches_role() -> None:
    for role, expected in ROLE_LIMITS.items():
        user = User(user_id=1, username="tester", role=role)
        assert user.daily_limit == expected
    assert User(user_id=1).role == UserRole.USER
