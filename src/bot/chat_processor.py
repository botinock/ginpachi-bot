from __future__ import annotations

from typing import TYPE_CHECKING

from bot.telegram import TelegramMessage

if TYPE_CHECKING:
    from db.models import Chat


class ChatProcessor:
    @staticmethod
    def get_chat_id_from_message(message: TelegramMessage) -> int | None:
        if message.chat.type != "private":
            return message.chat.id
        return None

    @staticmethod
    def create_chat_from_message(message: TelegramMessage) -> Chat:
        from db.models import Chat

        return Chat(
            chat_id=message.chat.id,
            chat_name=message.chat.title,
            chat_username=message.chat.username,
        )

    @staticmethod
    def update_chat_title_and_username(chat: Chat, message: TelegramMessage) -> Chat:
        chat.chat_name = message.chat.title
        chat.chat_username = message.chat.username
        return chat

    @staticmethod
    def get_chat_username_from_message(message: TelegramMessage) -> str | None:
        return message.chat.username

    @staticmethod
    def get_chat_name_from_message(message: TelegramMessage) -> str | None:
        return message.chat.title
