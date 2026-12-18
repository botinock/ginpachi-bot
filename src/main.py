import gc
import logging
import sys
from os import getenv

# Pause cyclic GC while importing aiogram's large Pydantic model tree to speed up cold start.
gc.disable()
try:
    from aiogram import Bot, Dispatcher
    from aiogram.webhook.aiohttp_server import SimpleRequestHandler, setup_application
    from aiohttp import web

    from bot.bot import bot as telegram_bot
    from bot.bot import close_resources, configure_webhook, router, set_commands
finally:
    gc.enable()

logger = logging.getLogger(__name__)

ADMIN_ID = getenv("ADMIN_ID")
HOST = getenv("HOST", "0.0.0.0")
PORT = int(getenv("PORT", "8080"))
WEBHOOK_PATH = getenv("WEBHOOK_PATH", "/webhook")
WEBHOOK_SECRET_TOKEN = getenv("WEBHOOK_SECRET_TOKEN")
SET_WEBHOOK_ON_STARTUP = getenv("SET_WEBHOOK_ON_STARTUP", "false").lower() in {
    "1",
    "true",
    "yes",
}
NOTIFY_ADMIN_ON_LIFECYCLE = getenv("NOTIFY_ADMIN_ON_LIFECYCLE", "false").lower() in {
    "1",
    "true",
    "yes",
}


async def on_startup(bot: Bot) -> None:
    if SET_WEBHOOK_ON_STARTUP:
        commands_ok = await set_commands(bot)
        webhook_ok = await configure_webhook(bot)
        logger.info("Startup registration: commands=%s, webhook=%s", commands_ok, webhook_ok)

    if NOTIFY_ADMIN_ON_LIFECYCLE and ADMIN_ID:
        await bot.send_message(ADMIN_ID, "Bot started!")


async def on_shutdown(bot: Bot) -> None:
    await close_resources()
    if NOTIFY_ADMIN_ON_LIFECYCLE and ADMIN_ID:
        await bot.send_message(ADMIN_ID, "Bot stopped!")


async def healthz(_request: web.Request) -> web.Response:
    return web.Response(text="ok")


def main() -> None:
    dp = Dispatcher()
    dp.include_router(router)

    dp.startup.register(on_startup)
    dp.shutdown.register(on_shutdown)

    app = web.Application()
    app.router.add_get("/healthz", healthz)

    # handle_in_background=False is required on serverless Cloud Run so CPU stays
    # allocated until the update finishes instead of throttling right after HTTP 200.
    webhook_requests_handler = SimpleRequestHandler(
        dispatcher=dp,
        bot=telegram_bot,
        handle_in_background=False,
        secret_token=WEBHOOK_SECRET_TOKEN,
    )
    webhook_requests_handler.register(app, path=WEBHOOK_PATH)

    setup_application(app, dp, bot=telegram_bot)

    web.run_app(app, host=HOST, port=PORT)


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO, stream=sys.stdout)
    main()
