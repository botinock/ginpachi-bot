import importlib
import inspect
import sys
from datetime import UTC, datetime
from types import ModuleType, SimpleNamespace
from typing import Any
from unittest.mock import AsyncMock

import pytest
from aiogram.filters import CommandObject
from google.genai.errors import ClientError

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


def test_import_main_does_not_initialize_heavy_clients(
    loaded_bot_modules: tuple[ModuleType, ModuleType],
) -> None:
    bot_mod, _ = loaded_bot_modules
    assert bot_mod._llm_client is None
    assert bot_mod._db_client is None


def test_main_startup_and_shutdown_use_aiogram_bot_param(
    loaded_bot_modules: tuple[ModuleType, ModuleType],
) -> None:
    _, main_mod = loaded_bot_modules
    # aiogram injects workflow_data['bot'] strictly by parameter name
    assert list(inspect.signature(main_mod.on_startup).parameters) == ["bot"]
    assert list(inspect.signature(main_mod.on_shutdown).parameters) == ["bot"]


def test_main_registers_sync_webhook_handler(
    loaded_bot_modules: tuple[ModuleType, ModuleType],
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    _, main_mod = loaded_bot_modules
    captured: dict[str, Any] = {}

    class FakeHandler:
        def __init__(self, **kwargs: Any) -> None:
            captured.update(kwargs)

        def register(self, app: Any, path: str) -> None:
            captured["path"] = path

    monkeypatch.setattr(main_mod, "SimpleRequestHandler", FakeHandler)
    monkeypatch.setattr(main_mod, "setup_application", lambda *a, **kw: None)
    monkeypatch.setattr(main_mod.web, "run_app", lambda *a, **kw: None)

    main_mod.main()

    assert captured["handle_in_background"] is False
    assert captured["path"] == "/webhook"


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
    notify = AsyncMock()
    monkeypatch.setattr(bot_mod, "_notify_admin", notify)

    msg = SimpleNamespace(
        reply=AsyncMock(),
        quote=None,
        reply_to_message=None,
        date=datetime.now(UTC),
    )
    cmd = CommandObject(prefix="/", command="word", args="猫")

    await bot_mod.command_explain_handler(msg, cmd)

    msg.reply.assert_awaited_once()
    assert "тимчасово недоступний" in msg.reply.await_args.args[0]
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
    create_photo = AsyncMock()
    monkeypatch.setattr(bot_mod.image_provider, "create_input_media_photo", create_photo)

    reply_msg = SimpleNamespace(edit_media=AsyncMock())
    msg = SimpleNamespace(
        reply=AsyncMock(return_value=reply_msg),
        quote=None,
        reply_to_message=None,
        date=datetime.now(UTC),
    )
    cmd = CommandObject(prefix="/", command="word", args="猫")

    await bot_mod.command_explain_handler(msg, cmd)

    msg.reply.assert_awaited_once_with("A &lt; B &amp; C")
    create_photo.assert_not_awaited()
    reply_msg.edit_media.assert_not_awaited()
    fake_user_repo.increment_request_count.assert_awaited_once_with(42)
