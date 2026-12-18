import time
from collections.abc import Awaitable, Callable
from typing import Any

from aiogram import BaseMiddleware
from aiogram.types import Message, TelegramObject


class AntiFloodMiddleware(BaseMiddleware):
    def __init__(self, rate_limit: float = 1.0):
        self.rate_limit = rate_limit
        self.users_last_request: dict[int, float] = {}

    async def __call__(
        self,
        handler: Callable[[TelegramObject, dict[str, Any]], Awaitable[Any]],
        event: TelegramObject,
        data: dict[str, Any],
    ) -> Any:
        if isinstance(event, Message) and event.from_user is not None:
            user_id = event.from_user.id
            now = time.time()

            last_request_time = self.users_last_request.get(user_id)
            if last_request_time is not None and (now - last_request_time) < self.rate_limit:
                await event.answer("Зачекай")
                return None

            self.users_last_request[user_id] = now

        return await handler(event, data)
