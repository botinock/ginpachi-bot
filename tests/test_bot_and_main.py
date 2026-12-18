import importlib
import sys
from datetime import UTC, datetime
from types import ModuleType, SimpleNamespace
from unittest.mock import AsyncMock

import pytest
from google.genai.errors import ClientError

from bot.telegram import TelegramChat, TelegramMessage, TelegramUser
from db.models import User


@pytest.fixture
def loaded_bot_modules(monkeypatch: pytest.MonkeyPatch) -> tuple[ModuleType, ModuleType]:
    monkeypatch.setenv("BOT_TOKEN", "123456:TESTTOKEN_abcdefghijklmnopqrstuvwxyz")
    monkeypatch.setenv("ADMIN_ID", "999")
    monkeypatch.setenv("USERS_COLLECTION", "users")
    monkeypatch.setenv("CHATS_COLLECTION", "chats")
    monkeypatch.setenv("BASE_URL", "https://example.run.app")
    monkeypatch.setenv("WEBHOOK_PATH", "/webhook")
    monkeypatch.setenv("WEBHOOK_SECRET_TOKEN", "secret")

    for mod_name in ("main", "bot.bot", "bot.filters"):
        sys.modules.pop(mod_name, None)

    bot_mod = importlib.import_module("bot.bot")
    main_mod = importlib.import_module("main")
    return bot_mod, main_mod


def _make_message(text: str = "/word 猫", user_id: int = 42) -> TelegramMessage:
    return TelegramMessage(
        message_id=10,
        chat=TelegramChat(id=42, type="private"),
        date=datetime.now(UTC),
        from_user=TelegramUser(id=user_id, username="tester"),
        text=text,
    )


def test_import_main_does_not_initialize_heavy_clients(
    loaded_bot_modules: tuple[ModuleType, ModuleType],
) -> None:
    bot_mod, _ = loaded_bot_modules
    assert bot_mod._llm_client is None
    assert bot_mod._db_client is None


async def test_webhook_handler_rejects_wrong_secret(
    loaded_bot_modules: tuple[ModuleType, ModuleType],
) -> None:
    _, main_mod = loaded_bot_modules
    req = SimpleNamespace(
        headers={"X-Telegram-Bot-Api-Secret-Token": "wrong"},
        json=AsyncMock(return_value={}),
    )
    resp = await main_mod.webhook_handler(req)
    assert resp.status == 401


async def test_webhook_handler_accepts_valid_secret_and_runs_sync(
    loaded_bot_modules: tuple[ModuleType, ModuleType],
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    _, main_mod = loaded_bot_modules
    handle_mock = AsyncMock(return_value=True)
    monkeypatch.setattr(main_mod, "handle_update", handle_mock)

    payload = {"update_id": 1, "message": {"message_id": 1, "chat": {"id": 1}, "text": "/help"}}
    req = SimpleNamespace(
        headers={"X-Telegram-Bot-Api-Secret-Token": "secret"},
        json=AsyncMock(return_value=payload),
    )
    resp = await main_mod.webhook_handler(req)
    assert resp.status == 200
    handle_mock.assert_awaited_once_with(payload)


async def test_explain_handler_handles_402_and_notifies_admin(
    loaded_bot_modules: tuple[ModuleType, ModuleType],
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    bot_mod, _ = loaded_bot_modules
    user = User(user_id=42, username="tester")
    monkeypatch.setattr(bot_mod, "update_user", AsyncMock(return_value=user))
    monkeypatch.setattr(bot_mod, "update_chat", AsyncMock())
    monkeypatch.setattr(
        bot_mod,
        "_explain_word",
        AsyncMock(side_effect=ClientError(402, {"error": {"code": 402, "message": "depleted"}})),
    )
    send_msg = AsyncMock(return_value={"message_id": 99})
    monkeypatch.setattr(bot_mod.tg, "send_message", send_msg)
    notify = AsyncMock()
    monkeypatch.setattr(bot_mod, "_notify_admin", notify)

    await bot_mod.command_explain_handler(_make_message(), "猫")

    send_msg.assert_awaited_once()
    assert "тимчасово недоступний" in send_msg.await_args.args[1]
    notify.assert_awaited_once()
    assert "402" in notify.await_args.args[0]


async def test_explain_handler_escapes_html_and_skips_none_image(
    loaded_bot_modules: tuple[ModuleType, ModuleType],
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    bot_mod, _ = loaded_bot_modules
    user = User(user_id=42, username="tester")
    fake_user_repo = SimpleNamespace(increment_request_count=AsyncMock())
    monkeypatch.setattr(bot_mod, "update_user", AsyncMock(return_value=user))
    monkeypatch.setattr(bot_mod, "update_chat", AsyncMock())
    monkeypatch.setattr(bot_mod, "_explain_word", AsyncMock(return_value=("A < B & C", True)))
    monkeypatch.setattr(bot_mod, "get_user_repository", lambda: fake_user_repo)
    monkeypatch.setattr(bot_mod.image_provider, "lookup_image", AsyncMock(return_value=None))
    download_img = AsyncMock()
    monkeypatch.setattr(bot_mod.image_provider, "download_image", download_img)
    send_msg = AsyncMock(return_value={"message_id": 99})
    edit_media = AsyncMock()
    monkeypatch.setattr(bot_mod.tg, "send_message", send_msg)
    monkeypatch.setattr(bot_mod.tg, "edit_message_media_photo", edit_media)

    await bot_mod.command_explain_handler(_make_message(), "猫")

    send_msg.assert_awaited_once_with(42, "A &lt; B &amp; C", reply_to_message_id=10)
    download_img.assert_not_awaited()
    edit_media.assert_not_awaited()
    fake_user_repo.increment_request_count.assert_awaited_once_with(42)


async def test_explain_handler_uploads_downloaded_image(
    loaded_bot_modules: tuple[ModuleType, ModuleType],
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    bot_mod, _ = loaded_bot_modules
    user = User(user_id=42, username="tester")
    fake_user_repo = SimpleNamespace(increment_request_count=AsyncMock())
    monkeypatch.setattr(bot_mod, "update_user", AsyncMock(return_value=user))
    monkeypatch.setattr(bot_mod, "update_chat", AsyncMock())
    monkeypatch.setattr(bot_mod, "_explain_word", AsyncMock(return_value=("猫 [ねこ] – Кіт", True)))
    monkeypatch.setattr(bot_mod, "get_user_repository", lambda: fake_user_repo)
    monkeypatch.setattr(
        bot_mod.image_provider, "lookup_image", AsyncMock(return_value="https://img/cat.jpg")
    )
    monkeypatch.setattr(
        bot_mod.image_provider, "download_image", AsyncMock(return_value=(b"JPGDATA", "image/jpeg"))
    )
    send_msg = AsyncMock(return_value={"message_id": 99})
    edit_media = AsyncMock()
    monkeypatch.setattr(bot_mod.tg, "send_message", send_msg)
    monkeypatch.setattr(bot_mod.tg, "edit_message_media_photo", edit_media)

    await bot_mod.command_explain_handler(_make_message(), "猫")

    edit_media.assert_awaited_once_with(
        42, 99, b"JPGDATA", "猫 [ねこ] – Кіт", content_type="image/jpeg"
    )
    fake_user_repo.increment_request_count.assert_awaited_once_with(42)


async def test_handle_update_blocks_non_admin_commands(
    loaded_bot_modules: tuple[ModuleType, ModuleType],
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    bot_mod, _ = loaded_bot_modules
    setup_mock = AsyncMock()
    monkeypatch.setattr(bot_mod, "command_setup_handler", setup_mock)

    update = {
        "update_id": 1,
        "message": {
            "message_id": 1,
            "date": 1700000000,
            "chat": {"id": 42, "type": "private"},
            "from": {"id": 42, "username": "not_admin"},
            "text": "/setup",
        },
    }
    handled = await bot_mod.handle_update(update)
    assert handled is False
    setup_mock.assert_not_awaited()
