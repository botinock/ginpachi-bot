from os import getenv

from bot.telegram import TelegramMessage

ADMIN_ID = getenv("ADMIN_ID")


def is_admin(message: TelegramMessage) -> bool:
    if not ADMIN_ID or message.from_user is None:
        return False
    return message.from_user.id == int(ADMIN_ID)
