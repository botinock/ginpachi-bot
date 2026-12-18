from __future__ import annotations

import asyncio
import html
import logging
from os import getenv
from typing import TYPE_CHECKING

from aiogram import Bot, Router
from aiogram.client.default import DefaultBotProperties
from aiogram.enums import ParseMode
from aiogram.filters import Command, CommandObject, CommandStart
from aiogram.types import BotCommand, BotCommandScopeDefault, Message

from bot.anti_flood import AntiFloodMiddleware
from bot.chat_processor import ChatProcessor
from bot.filters import IsAdmin
from bot.help import help_message, start_message
from bot.image_provider import ImageProvider
from bot.message_processor import MessageProcessor
from bot.user_processor import UserProcessor
from db.models import Chat, User, UserRole

if TYPE_CHECKING:
    from google.cloud.firestore import AsyncClient as FirestoreAsyncClient
    from google.genai.client import AsyncClient as GenAIAsyncClient

    from db.chat_repository import ChatRepository
    from db.user_repository import UserRepository

logger = logging.getLogger(__name__)

BOT_TOKEN = getenv("BOT_TOKEN")
if not BOT_TOKEN:
    raise ValueError("BOT_TOKEN environment variable is not set")

ADMIN_ID = getenv("ADMIN_ID")
BASE_URL = getenv("BASE_URL")
WEBHOOK_PATH = getenv("WEBHOOK_PATH")
WEBHOOK_SECRET_TOKEN = getenv("WEBHOOK_SECRET_TOKEN")

TELEGRAM_CAPTION_LIMIT = 1024

bot = Bot(token=BOT_TOKEN, default=DefaultBotProperties(parse_mode=ParseMode.HTML))
router = Router()
router.message.middleware(AntiFloodMiddleware(rate_limit=5.0))
image_provider = ImageProvider()

_llm_client: GenAIAsyncClient | None = None
_db_client: FirestoreAsyncClient | None = None
_user_repository: UserRepository | None = None
_chat_repository: ChatRepository | None = None


def get_llm_client() -> GenAIAsyncClient:
    """Lazily import google.genai and initialize the async client on first LLM call."""
    global _llm_client
    if _llm_client is None:
        from google import genai

        _llm_client = genai.Client().aio
    return _llm_client


def _get_db_client() -> FirestoreAsyncClient:
    global _db_client
    if _db_client is None:
        from db.client import get_db_client

        _db_client = get_db_client()
    return _db_client


def get_user_repository() -> UserRepository:
    global _user_repository
    if _user_repository is None:
        from db.user_repository import UserRepository

        _user_repository = UserRepository(_get_db_client())
    return _user_repository


def get_chat_repository() -> ChatRepository:
    global _chat_repository
    if _chat_repository is None:
        from db.chat_repository import ChatRepository

        _chat_repository = ChatRepository(_get_db_client())
    return _chat_repository


async def close_resources() -> None:
    global _llm_client, _db_client, _user_repository, _chat_repository
    await image_provider.close()
    if _llm_client is not None:
        await _llm_client.aclose()
        _llm_client = None
    if _db_client is not None:
        _db_client.close()
        _db_client = None
        _user_repository = None
        _chat_repository = None


def _format_chat_label(chat: Chat) -> str:
    if chat.chat_username:
        return f"@{chat.chat_username}"
    return chat.chat_name or str(chat.chat_id)


async def _notify_admin(text: str) -> None:
    if not ADMIN_ID:
        return
    try:
        await bot.send_message(ADMIN_ID, html.escape(text))
    except Exception:
        logger.exception("Failed to send notification to admin")


async def update_user(message: Message) -> User | None:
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
            await message.reply(error_message)
        return None

    return user


async def update_chat(message: Message) -> None:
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
    from llm.answer import write_answer

    return await write_answer(get_llm_client(), text)


@router.message(CommandStart())
async def command_start_handler(message: Message) -> None:
    await asyncio.gather(
        message.answer(start_message()),
        update_user(message),
        update_chat(message),
    )


@router.message(Command("help"))
async def command_help_handler(message: Message) -> None:
    await asyncio.gather(
        message.answer(help_message()),
        update_user(message),
        update_chat(message),
    )


@router.message(Command("word", "ex"))
async def command_explain_handler(message: Message, command: CommandObject) -> None:
    user, _ = await asyncio.gather(update_user(message), update_chat(message))
    if not user:
        return

    text = MessageProcessor.process_message(message, command)
    if not text:
        await message.reply("Введи слово, яке треба пояснити.")
        return

    from google.genai.errors import APIError

    try:
        answer, should_search_image = await _explain_word(text)
    except APIError as e:
        logger.exception("Gemini API error for word '%s': code=%s", text, e.code)
        if e.code in (402, 429):
            await message.reply("Вибач, зараз сервіс тимчасово недоступний. Спробуй пізніше.")
            await _notify_admin(f"Gemini API error ({e.code}): {e.message or e}")
        else:
            await message.reply("Не вдалося пояснити слово. Спробуй ще раз трохи пізніше.")
        return
    except Exception:
        logger.exception("Unexpected error while explaining word '%s'", text)
        await message.reply("Не вдалося пояснити слово. Спробуй ще раз трохи пізніше.")
        return

    safe_answer = html.escape(answer)
    reply_message = await message.reply(safe_answer)
    user_repo = get_user_repository()

    if should_search_image and len(safe_answer) <= TELEGRAM_CAPTION_LIMIT:
        image_url, _ = await asyncio.gather(
            image_provider.lookup_image(text),
            user_repo.increment_request_count(user.user_id),
        )
        if image_url:
            try:
                media = await image_provider.create_input_media_photo(image_url, safe_answer)
                await reply_message.edit_media(media=media)
            except Exception:
                logger.warning(
                    "Failed to attach image for word '%s' from url %s",
                    text,
                    image_url,
                    exc_info=True,
                )
    else:
        await user_repo.increment_request_count(user.user_id)


@router.message(Command("profile"))
async def command_profile_handler(message: Message) -> None:
    await asyncio.gather(update_user(message), update_chat(message))
    user_id = UserProcessor.get_user_id_from_message(message)
    if user_id is None:
        return
    user = await get_user_repository().get_user(user_id)
    if not user:
        await message.answer("В тебе ще немає профілю.")
        return

    profile_text = UserProcessor.get_user_profile_text(user)
    await message.answer(html.escape(profile_text))


@router.message(Command("top_users"), IsAdmin())
async def command_top_requests_handler(message: Message) -> None:
    top_users = await get_user_repository().list_top_users_by_requests(limit=10)
    response_lines = ["Топ користувачів за загальною кількістю запитів:"]
    for idx, user in enumerate(top_users, start=1):
        username_display = f"@{user.username}" if user.username else f"User ID: {user.user_id}"
        response_lines.append(f"{idx}. {username_display}: {user.total_requests_lifetime}")
    await message.answer(html.escape("\n".join(response_lines)))


@router.message(Command("top_users_today"), IsAdmin())
async def command_top_daily_requests_handler(message: Message) -> None:
    top_users = await get_user_repository().list_top_users_by_daily_requests(limit=10)
    response_lines = ["Топ користувачів за кількістю запитів сьогодні:"]
    idx = 1
    for user in top_users:
        if user.updated_at.date() != message.date.date():
            continue
        username_display = f"@{user.username}" if user.username else f"User ID: {user.user_id}"
        response_lines.append(f"{idx}. {username_display}: {user.request_count}")
        idx += 1
    await message.answer(html.escape("\n".join(response_lines)))


@router.message(Command("top_chats"), IsAdmin())
async def command_top_chats_handler(message: Message) -> None:
    top_chats = await get_chat_repository().list_top_chats_by_messages(limit=10)
    response_lines = ["Топ чатів за кількістю повідомлень:"]
    for idx, chat in enumerate(top_chats, start=1):
        response_lines.append(
            f"{idx}. {_format_chat_label(chat)}, {chat.chat_id}: {chat.message_count}"
        )
    await message.answer(html.escape("\n".join(response_lines)))


@router.message(Command("set_role"), IsAdmin())
async def command_set_role_handler(message: Message, command: CommandObject) -> None:
    role_arg = command.args.strip() if command.args else ""
    try:
        role = UserRole(role_arg)
    except ValueError:
        available = ", ".join(r.value for r in UserRole)
        await message.reply(f"Невідома роль. Доступні ролі: {available}")
        return
    if not message.reply_to_message or message.reply_to_message.from_user is None:
        await message.reply("Щоб встановити роль, відповідай на повідомлення користувача.")
        return
    target_user_id = message.reply_to_message.from_user.id
    await get_user_repository().set_role(target_user_id, role)
    await message.answer("Зроблено.")


@router.message(Command("send_mail"), IsAdmin())
async def command_send_mail_handler(message: Message, command: CommandObject) -> None:
    mail_text = command.args
    if not mail_text:
        await message.reply("Введи текст розсилки.")
        return

    error_user_list: list[User] = []
    error_chat_list: list[Chat] = []

    users = await get_user_repository().list_top_users_by_requests(limit=1000)
    for user in users:
        try:
            await bot.send_message(user.user_id, mail_text)
        except Exception:
            error_user_list.append(user)

    chats = await get_chat_repository().list_chats(limit=1000)
    for chat in chats:
        try:
            await bot.send_message(chat.chat_id, mail_text)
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
    await message.answer("Розсилка завершена.")


@router.message(Command("setup"), IsAdmin())
async def command_setup_handler(message: Message) -> None:
    commands_ok, webhook_ok = await asyncio.gather(set_commands(bot), configure_webhook(bot))
    await message.answer(f"Setup complete: commands={commands_ok}, webhook={webhook_ok}")


async def set_commands(bot_instance: Bot) -> bool:
    commands = [
        BotCommand(command="help", description="Викликати підказку"),
        BotCommand(command="word", description="Пояснити японське слово українською"),
        BotCommand(command="profile", description="Твій профіль"),
    ]
    return await bot_instance.set_my_commands(commands, BotCommandScopeDefault())


async def configure_webhook(bot_instance: Bot) -> bool:
    if not BASE_URL or not WEBHOOK_PATH:
        logger.warning("BASE_URL or WEBHOOK_PATH is not set; skipping webhook registration")
        return False
    return await bot_instance.set_webhook(
        f"{BASE_URL}{WEBHOOK_PATH}",
        secret_token=WEBHOOK_SECRET_TOKEN,
        allowed_updates=["message"],
    )
