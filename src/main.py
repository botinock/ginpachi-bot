import hmac
import logging
import sys
import time
from os import getenv

from aiohttp import web

from bot.bot import close_resources, configure_webhook, handle_update, set_commands, tg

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


async def on_startup(_app: web.Application) -> None:
    if SET_WEBHOOK_ON_STARTUP:
        commands_ok = await set_commands()
        webhook_ok = await configure_webhook()
        logger.info("Startup registration: commands=%s, webhook=%s", commands_ok, webhook_ok)

    if NOTIFY_ADMIN_ON_LIFECYCLE and ADMIN_ID:
        await tg.send_message(ADMIN_ID, "Bot started!")


async def on_shutdown(_app: web.Application) -> None:
    if NOTIFY_ADMIN_ON_LIFECYCLE and ADMIN_ID:
        await tg.send_message(ADMIN_ID, "Bot stopped!")
    await close_resources()


async def healthz(_request: web.Request) -> web.Response:
    return web.Response(text="ok")


async def webhook_handler(request: web.Request) -> web.Response:
    if WEBHOOK_SECRET_TOKEN:
        header_token = request.headers.get("X-Telegram-Bot-Api-Secret-Token", "")
        if not hmac.compare_digest(header_token, WEBHOOK_SECRET_TOKEN):
            return web.Response(status=401, text="Unauthorized")

    try:
        payload = await request.json()
    except Exception:
        return web.Response(status=400, text="Invalid JSON")

    update_id = payload.get("update_id") if isinstance(payload, dict) else None
    t0 = time.perf_counter()
    try:
        handled = await handle_update(payload) if isinstance(payload, dict) else False
    except Exception:
        logger.exception("Unhandled error processing update id=%s", update_id)
        return web.json_response({"ok": True})

    duration_ms = int((time.perf_counter() - t0) * 1000)
    status = "handled" if handled else "not handled"
    logger.info("Update id=%s is %s. Duration %d ms", update_id, status, duration_ms)
    return web.json_response({"ok": True})


def create_app() -> web.Application:
    app = web.Application()
    app.on_startup.append(on_startup)
    app.on_shutdown.append(on_shutdown)
    app.router.add_get("/healthz", healthz)
    app.router.add_post(WEBHOOK_PATH, webhook_handler)
    return app


def main() -> None:
    web.run_app(create_app(), host=HOST, port=PORT)


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO, stream=sys.stdout)
    main()
