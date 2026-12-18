from __future__ import annotations

import asyncio
import html
import logging
from os import getenv
from typing import Any

import aiohttp

from bot.anti_flood import AntiFloodLimiter
from bot.chat_processor import ChatProcessor
from bot.filters import is_admin
from bot.help import help_message, start_message
from bot.image_provider import ImageProvider
from bot.message_processor import MessageProcessor
from bot.telegram import TelegramClient, TelegramMessage, parse_command
from bot.user_processor import UserProcessor
from db.chat_repository import ChatRepository
from db.client import FirestoreRestClient, create_firestore_client
from db.models import Chat, User, UserRole
from db.user_repository import UserRepository
from gcp_auth import GCPTokenProvider
from llm.answer import GeminiAPIError, GeminiRestClient, write_answer

logger = logging.getLogger(__name__)

BOT_TOKEN = getenv("BOT_TOKEN")
if not BOT_TOKEN:
    raise ValueError("BOT_TOKEN environment variable is not set")

ADMIN_ID = getenv("ADMIN_ID")
BASE_URL = getenv("BASE_URL")
WEBHOOK_PATH = getenv("WEBHOOK_PATH")
WEBHOOK_SECRET_TOKEN = getenv("WEBHOOK_SECRET_TOKEN")

TELEGRAM_CAPTION_LIMIT = 1024

tg = TelegramClient(token=BOT_TOKEN)
anti_flood = AntiFloodLimiter(rate_limit=5.0)
image_provider = ImageProvider()

_gcp_session: aiohttp.ClientSession | None = None
_token_provider: GCPTokenProvider | None = None
_llm_client: GeminiRestClient | None = None
_db_client: FirestoreRestClient | None = None
_user_repository: UserRepository | None = None
_chat_repository: ChatRepository | None = None


def _get_gcp_session() -> aiohttp.ClientSession:
    global _gcp_session
    if _gcp_session is None or _gcp_session.closed:
        _gcp_session = aiohttp.ClientSession(timeout=aiohttp.ClientTimeout(total=30))
    return _gcp_session


def _get_token_provider() -> GCPTokenProvider:
    global _token_provider
    if _token_provider is None:
        _token_provider = GCPTokenProvider(_get_gcp_session)
    return _token_provider


def get_llm_client() -> GeminiRestClient:
    global _llm_client
    if _llm_client is None:
        _llm_client = GeminiRestClient(_get_token_provider(), _get_gcp_session)
    return _llm_client


def _get_db_client() -> FirestoreRestClient:
    global _db_client
    if _db_client is None:
        _db_client = create_firestore_client(_get_token_provider(), _get_gcp_session)
    return _db_client


def get_user_repository() -> UserRepository:
    global _user_repository
    if _user_repository is None:
        _user_repository = UserRepository(_get_db_client())
    return _user_repository


def get_chat_repository() -> ChatRepository:
    global _chat_repository
    if _chat_repository is None:
        _chat_repository = ChatRepository(_get_db_client())
    return _chat_repository


async def close_resources() -> None:
    global _gcp_session, _token_provider, _llm_client, _db_client
    global _user_repository, _chat_repository
    await asyncio.gather(tg.close(), image_provider.close())
    if _gcp_session is not None and not _gcp_session.closed:
        await _gcp_session.close()
    _gcp_session = None
    _token_provider = None
    _llm_client = None
    _db_client = None
    _user_repository = None
    _chat_repository = None


def _format_chat_label(chat: Chat) -> str:
    if chat.chat_username:
        return f"@{chat.chat_username}"
    return chat.chat_name or str(chat.chat_id)


async def _reply(message: TelegramMessage, text: str) -> dict[str, Any]:
    return await tg.send_message(
        message.chat.id,
        text,
        reply_to_message_id=message.message_id,
    )


async def _answer(message: TelegramMessage, text: str) -> dict[str, Any]:
    return await tg.send_message(message.chat.id, text)


async def _notify_admin(text: str) -> None:
    if not ADMIN_ID:
        return
    try:
        await tg.send_message(ADMIN_ID, html.escape(text))
    except Exception:
        logger.exception("Failed to send notification to admin")


async def update_user(message: TelegramMessage) -> User | None:
    user_id = UserProcessor.get_user_id_from_message(message)
    if user_id is None:
        return None

    user_repo = get_user_repository()
    user = await user_repo.get_user(user_id)
    if not user:
        user = UserProcessor.create_user_from_message(message)
        await user_repo.create_user(user)
        await _notify_admin(f"Новий юзер! {user.user_id} (@{user.username})")

    if user.username != UserProcessor.get_username_from_message(message):
        user = UserProcessor.update_user_username(user, message)
        await user_repo.update_user(user)

    if user.updated_at.date() < message.date.date():
        await user_repo.reset_daily_limit(user.user_id)
        user.request_count = 0

    can_make_request, error_message = UserProcessor.can_user_make_request(user)
    if not can_make_request:
        if error_message:
            await _reply(message, error_message)
        return None

    return user


async def update_chat(message: TelegramMessage) -> None:
    chat_id = ChatProcessor.get_chat_id_from_message(message)
    if chat_id is None:
        return
    chat_repo = get_chat_repository()
    chat = await chat_repo.get_chat(chat_id)
    if not chat:
        chat = ChatProcessor.create_chat_from_message(message)
        await chat_repo.create_chat(chat)
        await _notify_admin(f"Новий чат! {_format_chat_label(chat)}, {chat.chat_id}")

    if chat.chat_username != ChatProcessor.get_chat_username_from_message(
        message
    ) or chat.chat_name != ChatProcessor.get_chat_name_from_message(message):
        chat = ChatProcessor.update_chat_title_and_username(chat, message)
        await chat_repo.update_chat(chat_id, chat)

    await chat_repo.increment_message_count(chat_id)


async def _explain_word(text: str) -> tuple[str, bool]:
    return await write_answer(get_llm_client(), text)


async def command_start_handler(message: TelegramMessage) -> None:
    await asyncio.gather(
        _answer(message, start_message()),
        update_user(message),
        update_chat(message),
    )


async def command_help_handler(message: TelegramMessage) -> None:
    await asyncio.gather(
        _answer(message, help_message()),
        update_user(message),
        update_chat(message),
    )


async def command_explain_handler(message: TelegramMessage, command_args: str | None) -> None:
    user, _ = await asyncio.gather(update_user(message), update_chat(message))
    if not user:
        return

    text = MessageProcessor.process_message(message, command_args)
    if not text:
        await _reply(message, "Введи слово, яке треба пояснити.")
        return

    try:
        answer, should_search_image = await _explain_word(text)
    except GeminiAPIError as e:
        logger.exception("Gemini API error for word '%s': code=%s", text, e.code)
        if e.code in (402, 429):
            await _reply(message, "Вибач, зараз сервіс тимчасово недоступний. Спробуй пізніше.")
            await _notify_admin(f"Gemini API error ({e.code}): {e.message}")
        else:
            await _reply(message, "Не вдалося пояснити слово. Спробуй ще раз трохи пізніше.")
        return
    except Exception:
        logger.exception("Unexpected error while explaining word '%s'", text)
        await _reply(message, "Не вдалося пояснити слово. Спробуй ще раз трохи пізніше.")
        return

    safe_answer = html.escape(answer)
    reply_result = await _reply(message, safe_answer)
    reply_message_id = reply_result.get("message_id")
    user_repo = get_user_repository()

    if (
        should_search_image
        and reply_message_id is not None
        and len(safe_answer) <= TELEGRAM_CAPTION_LIMIT
    ):
        image_url, _ = await asyncio.gather(
            image_provider.lookup_image(text),
            user_repo.increment_request_count(user.user_id),
        )
        if image_url:
            downloaded = await image_provider.download_image(image_url)
            if downloaded is not None:
                photo_bytes, content_type = downloaded
                try:
                    await tg.edit_message_media_photo(
                        message.chat.id,
                        int(reply_message_id),
                        photo_bytes,
                        safe_answer,
                        content_type=content_type,
                    )
                except Exception:
                    logger.warning(
                        "Failed to attach image for word '%s' from url %s",
                        text,
                        image_url,
                        exc_info=True,
                    )
    else:
        await user_repo.increment_request_count(user.user_id)


async def command_profile_handler(message: TelegramMessage) -> None:
    await asyncio.gather(update_user(message), update_chat(message))
    user_id = UserProcessor.get_user_id_from_message(message)
    if user_id is None:
        return
    user = await get_user_repository().get_user(user_id)
    if not user:
        await _answer(message, "В тебе ще немає профілю.")
        return

    profile_text = UserProcessor.get_user_profile_text(user)
    await _answer(message, html.escape(profile_text))


async def command_top_requests_handler(message: TelegramMessage) -> None:
    top_users = await get_user_repository().list_top_users_by_requests(limit=10)
    response_lines = ["Топ користувачів за загальною кількістю запитів:"]
    for idx, user in enumerate(top_users, start=1):
        username_display = f"@{user.username}" if user.username else f"User ID: {user.user_id}"
        response_lines.append(f"{idx}. {username_display}: {user.total_requests_lifetime}")
    await _answer(message, html.escape("\n".join(response_lines)))


async def command_top_daily_requests_handler(message: TelegramMessage) -> None:
    top_users = await get_user_repository().list_top_users_by_daily_requests(limit=10)
    response_lines = ["Топ користувачів за кількістю запитів сьогодні:"]
    idx = 1
    for user in top_users:
        if user.updated_at.date() != message.date.date():
            continue
        username_display = f"@{user.username}" if user.username else f"User ID: {user.user_id}"
        response_lines.append(f"{idx}. {username_display}: {user.request_count}")
        idx += 1
    await _answer(message, html.escape("\n".join(response_lines)))


async def command_top_chats_handler(message: TelegramMessage) -> None:
    top_chats = await get_chat_repository().list_top_chats_by_messages(limit=10)
    response_lines = ["Топ чатів за кількістю повідомлень:"]
    for idx, chat in enumerate(top_chats, start=1):
        response_lines.append(
            f"{idx}. {_format_chat_label(chat)}, {chat.chat_id}: {chat.message_count}"
        )
    await _answer(message, html.escape("\n".join(response_lines)))


async def command_set_role_handler(message: TelegramMessage, command_args: str | None) -> None:
    role_arg = command_args.strip() if command_args else ""
    try:
        role = UserRole(role_arg)
    except ValueError:
        available = ", ".join(r.value for r in UserRole)
        await _reply(message, f"Невідома роль. Доступні ролі: {available}")
        return
    if not message.reply_to_message or message.reply_to_message.from_user is None:
        await _reply(message, "Щоб встановити роль, відповідай на повідомлення користувача.")
        return
    target_user_id = message.reply_to_message.from_user.id
    await get_user_repository().set_role(target_user_id, role)
    await _answer(message, "Зроблено.")


async def command_send_mail_handler(message: TelegramMessage, command_args: str | None) -> None:
    if not command_args:
        await _reply(message, "Введи текст розсилки.")
        return

    error_user_list: list[User] = []
    error_chat_list: list[Chat] = []

    users = await get_user_repository().list_top_users_by_requests(limit=1000)
    for user in users:
        try:
            await tg.send_message(user.user_id, command_args)
        except Exception:
            error_user_list.append(user)

    chats = await get_chat_repository().list_chats(limit=1000)
    for chat in chats:
        try:
            await tg.send_message(chat.chat_id, command_args)
        except Exception:
            error_chat_list.append(chat)

    if error_user_list:
        error_lines = ["Не вдалося надіслати повідомлення наступним користувачам:"]
        for user in error_user_list:
            error_lines.append(f"- @{user.username}, {user.user_id}")
        await _notify_admin("\n".join(error_lines))
    if error_chat_list:
        error_lines = ["Не вдалося надіслати повідомлення наступним чатам:"]
        for chat in error_chat_list:
            error_lines.append(f"- {_format_chat_label(chat)}, {chat.chat_id}")
        await _notify_admin("\n".join(error_lines))
    await _answer(message, "Розсилка завершена.")


async def command_setup_handler(message: TelegramMessage) -> None:
    commands_ok, webhook_ok = await asyncio.gather(set_commands(), configure_webhook())
    await _answer(message, f"Setup complete: commands={commands_ok}, webhook={webhook_ok}")


async def set_commands() -> bool:
    commands = [
        {"command": "help", "description": "Викликати підказку"},
        {"command": "word", "description": "Пояснити японське слово українською"},
        {"command": "profile", "description": "Твій профіль"},
    ]
    return await tg.set_my_commands(commands)


async def configure_webhook() -> bool:
    if not BASE_URL or not WEBHOOK_PATH:
        logger.warning("BASE_URL or WEBHOOK_PATH is not set; skipping webhook registration")
        return False
    return await tg.set_webhook(
        f"{BASE_URL}{WEBHOOK_PATH}",
        secret_token=WEBHOOK_SECRET_TOKEN,
        allowed_updates=["message"],
    )


_PUBLIC_COMMANDS = {"start", "help", "word", "ex", "profile"}
_ADMIN_COMMANDS = {
    "setup",
    "top_users",
    "top_users_today",
    "top_chats",
    "set_role",
    "send_mail",
}


async def handle_update(update: dict[str, Any]) -> bool:
    """Process a single Telegram Update payload. Returns True if a command was handled."""
    raw_message = update.get("message")
    if not isinstance(raw_message, dict):
        return False

    message = TelegramMessage.from_dict(raw_message)
    parsed = parse_command(message.text)
    if parsed is None:
        return False

    command, args = parsed
    if command not in _PUBLIC_COMMANDS and command not in _ADMIN_COMMANDS:
        return False

    if message.from_user is not None and anti_flood.is_limited(message.from_user.id):
        await _answer(message, "Зачекай")
        return True

    if command in _ADMIN_COMMANDS:
        if not is_admin(message):
            return False
        if command == "setup":
            await command_setup_handler(message)
        elif command == "top_users":
            await command_top_requests_handler(message)
        elif command == "top_users_today":
            await command_top_daily_requests_handler(message)
        elif command == "top_chats":
            await command_top_chats_handler(message)
        elif command == "set_role":
            await command_set_role_handler(message, args)
        elif command == "send_mail":
            await command_send_mail_handler(message, args)
        return True

    if command == "start":
        await command_start_handler(message)
    elif command == "help":
        await command_help_handler(message)
    elif command in ("word", "ex"):
        await command_explain_handler(message, args)
    elif command == "profile":
        await command_profile_handler(message)
    return True
