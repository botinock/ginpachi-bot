from datetime import UTC, datetime

from db.client import decode_fields, encode_fields
from db.models import Chat, User, UserRole


def test_firestore_value_roundtrip_all_types() -> None:
    now = datetime(2026, 12, 18, 21, 45, 0, 123456, tzinfo=UTC)
    original = {
        "none_val": None,
        "bool_true": True,
        "bool_false": False,
        "int_val": 1234567890123,
        "float_val": 3.14,
        "str_val": "猫",
        "dt_val": now,
        "nested": {"a": 1, "b": ["x", 2]},
    }
    encoded = encode_fields(original)
    assert encoded["bool_true"] == {"booleanValue": True}
    assert encoded["int_val"] == {"integerValue": "1234567890123"}
    assert encoded["dt_val"] == {"timestampValue": "2026-12-18T21:45:00.123456Z"}

    decoded = decode_fields(encoded)
    assert decoded == original


def test_user_and_chat_firestore_roundtrip() -> None:
    user = User(
        user_id=42,
        username="kirirou",
        role=UserRole.PREMIUM_USER,
        request_count=7,
        total_requests_lifetime=99,
    )
    restored_user = User.from_dict(decode_fields(encode_fields(user.to_dict())))
    assert restored_user == user
    assert restored_user.daily_limit == 250

    chat = Chat(chat_id=-100123, chat_name="JP", chat_username=None, message_count=12)
    restored_chat = Chat.from_dict(decode_fields(encode_fields(chat.to_dict())))
    assert restored_chat == chat
