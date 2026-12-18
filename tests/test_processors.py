from datetime import UTC, datetime

from bot.chat_processor import ChatProcessor
from bot.message_processor import MessageProcessor
from bot.telegram import TelegramChat, TelegramMessage, TelegramUser, parse_command
from bot.user_processor import UserProcessor
from db.models import User


def _msg(
    *,
    chat_type: str = "supergroup",
    quote_text: str | None = None,
    reply_text: str | None = None,
) -> TelegramMessage:
    reply_msg = (
        TelegramMessage(
            message_id=1,
            chat=TelegramChat(id=-100, type=chat_type),
            date=datetime.now(UTC),
            text=reply_text,
        )
        if reply_text is not None
        else None
    )
    return TelegramMessage(
        message_id=2,
        chat=TelegramChat(id=-100, type=chat_type, title="JP Chat", username="jpchat"),
        date=datetime.now(UTC),
        from_user=TelegramUser(id=123, username="kirirou"),
        quote_text=quote_text,
        reply_to_message=reply_msg,
    )


def test_parse_command() -> None:
    assert parse_command("/word 猫") == ("word", "猫")
    assert parse_command("/WORD@ginpachi_bot  猫 ") == ("word", "猫 ")
    assert parse_command("/help") == ("help", None)
    assert parse_command("/send_mail line1\nline2") == ("send_mail", "line1\nline2")
    assert parse_command("hello") is None
    assert parse_command("/") is None
    assert parse_command(None) is None


def test_message_processor_priority_and_strip() -> None:
    msg = _msg(quote_text="犬", reply_text="鳥")
    assert MessageProcessor.process_message(msg, "  猫  ") == "猫"
    assert MessageProcessor.process_message(msg, None) == "犬"

    msg_reply_only = _msg(reply_text=" 桜 ")
    assert MessageProcessor.process_message(msg_reply_only, None) == "桜"

    assert MessageProcessor.process_message(_msg(), None) is None


def test_user_processor_limits_and_username_requirement() -> None:
    no_username = User(user_id=1, username=None)
    allowed, err = UserProcessor.can_user_make_request(no_username)
    assert allowed is False
    assert err is not None

    exhausted = User(user_id=1, username="u", request_count=50)
    allowed, err = UserProcessor.can_user_make_request(exhausted)
    assert allowed is False
    assert err is not None

    ok_user = User(user_id=1, username="u", request_count=10)
    assert UserProcessor.can_user_make_request(ok_user) == (True, None)


def test_chat_processor_ignores_private_chats() -> None:
    private_msg = _msg(chat_type="private")
    assert ChatProcessor.get_chat_id_from_message(private_msg) is None

    group_msg = _msg(chat_type="supergroup")
    assert ChatProcessor.get_chat_id_from_message(group_msg) == -100
