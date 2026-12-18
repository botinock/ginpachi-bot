import asyncio
import logging
import os

import aiohttp
from aiogram.types import InputMediaPhoto, URLInputFile

logger = logging.getLogger(__name__)

IMAGE_API_KEY = os.getenv("IMAGE_API_KEY")
IMAGE_CX = os.getenv("IMAGE_CX")

_USER_AGENT = (
    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) "
    "AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
)


class ImageProvider:
    def __init__(self) -> None:
        self._session: aiohttp.ClientSession | None = None

    def _get_session(self) -> aiohttp.ClientSession:
        if self._session is None or self._session.closed:
            self._session = aiohttp.ClientSession(timeout=aiohttp.ClientTimeout(total=10))
        return self._session

    async def close(self) -> None:
        if self._session is not None and not self._session.closed:
            await self._session.close()
            self._session = None

    async def lookup_image(self, word: str) -> str | None:
        if not IMAGE_API_KEY or not IMAGE_CX:
            logger.warning("IMAGE_API_KEY or IMAGE_CX is not configured; skipping image lookup")
            return None

        params = {
            "q": f"{word}とは",
            "cx": IMAGE_CX,
            "key": IMAGE_API_KEY,
            "searchType": "image",
            "num": 1,
            "lr": "lang_ja",
            "hl": "ja",
            "gl": "jp",
        }

        try:
            session = self._get_session()
            async with session.get(
                "https://customsearch.googleapis.com/customsearch/v1",
                params=params,
            ) as response:
                response.raise_for_status()
                data = await response.json()
                if items := data.get("items"):
                    return items[0].get("link")
                return None
        except aiohttp.ClientError as e:
            logger.warning("Network error fetching image for '%s': %s", word, e)
            return None
        except TimeoutError:
            logger.warning("Timeout fetching image for '%s'", word)
            return None
        except asyncio.CancelledError:
            raise
        except Exception:
            logger.exception("Unexpected error fetching image for '%s'", word)
            return None

    async def create_input_media_photo(self, image_url: str, caption: str) -> InputMediaPhoto:
        media = URLInputFile(
            image_url,
            headers={"User-Agent": _USER_AGENT},
        )
        return InputMediaPhoto(media=media, caption=caption)
