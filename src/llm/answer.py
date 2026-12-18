from __future__ import annotations

import asyncio
import json
import logging
from collections.abc import Callable
from os import getenv
from typing import Any

import aiohttp

from gcp_auth import GCPTokenProvider
from llm.config import GENERATION_CONFIG, MODEL_NAME
from llm.models import WordResponse
from llm.prompts.explain import EXPLAIN_PROMPT

logger = logging.getLogger(__name__)


class GeminiAPIError(RuntimeError):
    def __init__(self, code: int, message: str) -> None:
        super().__init__(f"Gemini API error ({code}): {message}")
        self.code = code
        self.message = message


class GeminiRestClient:
    def __init__(
        self,
        token_provider: GCPTokenProvider,
        get_session: Callable[[], aiohttp.ClientSession],
    ) -> None:
        self._token_provider = token_provider
        self._get_session = get_session

    async def generate_content(
        self,
        *,
        model: str,
        prompt: str,
        generation_config: dict[str, Any],
    ) -> str:
        use_vertex = getenv("GOOGLE_GENAI_USE_VERTEXAI", "").lower() in {"1", "true", "yes"}
        if use_vertex:
            project = getenv("GOOGLE_CLOUD_PROJECT") or getenv("FIRESTORE_PROJECT_ID")
            if not project:
                raise ValueError("GOOGLE_CLOUD_PROJECT environment variable is not set")
            location = getenv("GOOGLE_CLOUD_LOCATION", "global")
            host = (
                "aiplatform.googleapis.com"
                if location == "global"
                else f"{location}-aiplatform.googleapis.com"
            )
            url = (
                f"https://{host}/v1/projects/{project}/locations/{location}"
                f"/publishers/google/models/{model}:generateContent"
            )
            token = await self._token_provider.get_token()
            headers = {"Authorization": f"Bearer {token}"}
            params = None
        else:
            api_key = getenv("GEMINI_API_KEY") or getenv("GOOGLE_API_KEY")
            if not api_key:
                raise ValueError("GEMINI_API_KEY environment variable is not set")
            url = f"https://generativelanguage.googleapis.com/v1beta/models/{model}:generateContent"
            headers = {}
            params = {"key": api_key}

        payload = {
            "contents": [{"role": "user", "parts": [{"text": prompt}]}],
            "generationConfig": generation_config,
        }

        session = self._get_session()
        async with session.post(url, headers=headers, params=params, json=payload) as resp:
            data = await resp.json(content_type=None)
            if not resp.ok:
                err = data.get("error", {}) if isinstance(data, dict) else {}
                code = int(err.get("code", resp.status)) if isinstance(err, dict) else resp.status
                message = str(err.get("message", data)) if isinstance(err, dict) else str(data)
                raise GeminiAPIError(code, message)

        candidates = data.get("candidates") if isinstance(data, dict) else None
        if not candidates:
            raise ValueError("Empty response from Gemini")
        parts = candidates[0].get("content", {}).get("parts", [])
        text = "".join(str(p.get("text", "")) for p in parts if isinstance(p, dict))
        if not text:
            raise ValueError("Empty response from Gemini")
        return text


async def write_answer(
    client: GeminiRestClient,
    text: str,
    *,
    max_attempts: int = 3,
    retry_delay: float = 2.0,
) -> tuple[str, bool]:
    prompt = EXPLAIN_PROMPT.format(word=text)
    raw_text: str | None = None

    for attempt in range(1, max_attempts + 1):
        try:
            raw_text = await client.generate_content(
                model=MODEL_NAME,
                prompt=prompt,
                generation_config=GENERATION_CONFIG,
            )
            break
        except GeminiAPIError as e:
            if e.code >= 500 and attempt < max_attempts:
                logger.warning(
                    "Transient Gemini 5xx error (%s), retry %d/%d",
                    e.code,
                    attempt,
                    max_attempts,
                )
                await asyncio.sleep(retry_delay)
                continue
            raise

    if not raw_text:
        raise ValueError("Empty response from Gemini")

    try:
        data = json.loads(raw_text)
        result = WordResponse(
            answer=str(data["answer"]),
            should_search_image=bool(data["should_search_image"]),
        )
        return result.answer, result.should_search_image
    except Exception:
        logger.warning("Error parsing JSON response; returning raw text", exc_info=True)
        return raw_text, False
