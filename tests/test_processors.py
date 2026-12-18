from types import SimpleNamespace
from typing import Any, cast

from aiogram.filters import CommandObject
from aiogram.types import Message

from bot.chat_processor import ChatProcessor
from bot.message_processor import MessageProcessor
from bot.user_processor import UserProcessor
from db.models import User


def _msg(**kwargs: Any) -> Message:
    defaults: dict[str, Any] = {
        "from_user": SimpleNamespace(id=123, username="kirirou"),
        "chat": SimpleNamespace(id=-100, type="supergroup", title="JP Chat", username="jpchat"),
        "quote": None,
        "reply_to_message": None,
    }
    defaults.update(kwargs)
    return cast(Message, SimpleNamespace(**defaults))


def test_message_processor_priority_and_strip() -> None:
    cmd_with_arg = CommandObject(prefix="/", command="word", args="  猫  ")
    msg = _msg(
        quote=SimpleNamespace(text="犬"),
        reply_to_message=SimpleNamespace(text="鳥"),
    )
    assert MessageProcessor.process_message(msg, cmd_with_arg) == "猫"

    cmd_empty = CommandObject(prefix="/", command="word", args=None)
    assert MessageProcessor.process_message(msg, cmd_empty) == "犬"

    msg_reply_only = _msg(reply_to_message=SimpleNamespace(text=" 桜 "))
    assert MessageProcessor.process_message(msg_reply_only, cmd_empty) == "桜"

    assert MessageProcessor.process_message(_msg(), cmd_empty) is None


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
    private_msg = _msg(chat=SimpleNamespace(id=123, type="private", title=None, username="u"))
    assert ChatProcessor.get_chat_id_from_message(private_msg) is None

    group_msg = _msg()
    assert ChatProcessor.get_chat_id_from_message(group_msg) == -100
