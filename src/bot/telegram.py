from __future__ import annotations

import json
import logging
from dataclasses import dataclass
from datetime import UTC, datetime
from typing import Any

import aiohttp

logger = logging.getLogger(__name__)


class TelegramAPIError(RuntimeError):
    def __init__(self, method: str, status: int, description: str) -> None:
        super().__init__(f"Telegram API {method} failed ({status}): {description}")
        self.method = method
        self.status = status
        self.description = description


@dataclass(slots=True)
class TelegramUser:
    id: int
    username: str | None = None

    @classmethod
    def from_dict(cls, data: dict[str, Any]) -> TelegramUser:
        return cls(
            id=int(data["id"]),
            username=data.get("username"),
        )


@dataclass(slots=True)
class TelegramChat:
    id: int
    type: str
    title: str | None = None
    username: str | None = None

    @classmethod
    def from_dict(cls, data: dict[str, Any]) -> TelegramChat:
        return cls(
            id=int(data["id"]),
            type=str(data.get("type", "private")),
            title=data.get("title"),
            username=data.get("username"),
        )


@dataclass(slots=True)
class TelegramMessage:
    message_id: int
    chat: TelegramChat
    date: datetime
    from_user: TelegramUser | None = None
    text: str | None = None
    quote_text: str | None = None
    reply_to_message: TelegramMessage | None = None

    @classmethod
    def from_dict(cls, data: dict[str, Any]) -> TelegramMessage:
        raw_user = data.get("from")
        raw_quote = data.get("quote")
        raw_reply = data.get("reply_to_message")
        timestamp = int(data.get("date", 0))
        return cls(
            message_id=int(data["message_id"]),
            chat=TelegramChat.from_dict(data["chat"]),
            date=datetime.fromtimestamp(timestamp, tz=UTC),
            from_user=TelegramUser.from_dict(raw_user) if isinstance(raw_user, dict) else None,
            text=data.get("text"),
            quote_text=raw_quote.get("text") if isinstance(raw_quote, dict) else None,
            reply_to_message=(cls.from_dict(raw_reply) if isinstance(raw_reply, dict) else None),
        )


def parse_command(text: str | None) -> tuple[str, str | None] | None:
    """Parse '/cmd[@bot] [args]' into (command_name, args_or_none)."""
    if not text or not text.startswith("/"):
        return None
    parts = text.split(maxsplit=1)
    cmd_token = parts[0][1:]
    if not cmd_token:
        return None
    command = cmd_token.split("@", 1)[0].lower()
    args = parts[1] if len(parts) > 1 else None
    return command, args


class TelegramClient:
    def __init__(self, token: str, timeout_seconds: float = 15.0) -> None:
        self._base_url = f"https://api.telegram.org/bot{token}"
        self._timeout = aiohttp.ClientTimeout(total=timeout_seconds)
        self._session: aiohttp.ClientSession | None = None

    def _get_session(self) -> aiohttp.ClientSession:
        if self._session is None or self._session.closed:
            self._session = aiohttp.ClientSession(timeout=self._timeout)
        return self._session

    async def close(self) -> None:
        if self._session is not None and not self._session.closed:
            await self._session.close()
            self._session = None

    async def _call_json(self, method: str, payload: dict[str, Any]) -> Any:
        session = self._get_session()
        async with session.post(f"{self._base_url}/{method}", json=payload) as resp:
            data = await resp.json(content_type=None)
            if not resp.ok or not data.get("ok"):
                desc = data.get("description", resp.reason or "Unknown error")
                raise TelegramAPIError(method, resp.status, str(desc))
            return data.get("result")

    async def send_message(
        self,
        chat_id: int | str,
        text: str,
        *,
        reply_to_message_id: int | None = None,
        parse_mode: str = "HTML",
    ) -> dict[str, Any]:
        payload: dict[str, Any] = {
            "chat_id": chat_id,
            "text": text,
            "parse_mode": parse_mode,
        }
        if reply_to_message_id is not None:
            payload["reply_parameters"] = {"message_id": reply_to_message_id}
        result = await self._call_json("sendMessage", payload)
        return result if isinstance(result, dict) else {}

    async def edit_message_media_photo(
        self,
        chat_id: int | str,
        message_id: int,
        photo_bytes: bytes,
        caption: str,
        *,
        filename: str = "image.jpg",
        content_type: str = "image/jpeg",
        parse_mode: str = "HTML",
    ) -> dict[str, Any]:
        media = {
            "type": "photo",
            "media": "attach://photo",
            "caption": caption,
            "parse_mode": parse_mode,
        }
        form = aiohttp.FormData()
        form.add_field("chat_id", str(chat_id))
        form.add_field("message_id", str(message_id))
        form.add_field("media", json.dumps(media))
        form.add_field("photo", photo_bytes, filename=filename, content_type=content_type)

        session = self._get_session()
        async with session.post(f"{self._base_url}/editMessageMedia", data=form) as resp:
            data = await resp.json(content_type=None)
            if not resp.ok or not data.get("ok"):
                desc = data.get("description", resp.reason or "Unknown error")
                raise TelegramAPIError("editMessageMedia", resp.status, str(desc))
            result = data.get("result")
            return result if isinstance(result, dict) else {}

    async def set_my_commands(self, commands: list[dict[str, str]]) -> bool:
        result = await self._call_json(
            "setMyCommands",
            {"commands": commands, "scope": {"type": "default"}},
        )
        return bool(result)

    async def set_webhook(
        self,
        url: str,
        *,
        secret_token: str | None = None,
        allowed_updates: list[str] | None = None,
    ) -> bool:
        payload: dict[str, Any] = {"url": url}
        if secret_token:
            payload["secret_token"] = secret_token
        if allowed_updates is not None:
            payload["allowed_updates"] = allowed_updates
        result = await self._call_json("setWebhook", payload)
        return bool(result)
