import json
import logging

from google.genai.client import AsyncClient
from google.genai.errors import ServerError
from tenacity import retry, retry_if_exception_type, stop_after_attempt, wait_fixed

from llm.config import GENERATION_CONFIG
from llm.models import WordResponse
from llm.prompts.explain import EXPLAIN_PROMPT

logger = logging.getLogger(__name__)


@retry(
    stop=stop_after_attempt(3),
    wait=wait_fixed(2),
    retry=retry_if_exception_type(ServerError),
    reraise=True,
)
async def write_answer(client: AsyncClient, text: str) -> tuple[str, bool]:
    response = await client.models.generate_content(
        model="gemini-3-flash-preview",
        contents=EXPLAIN_PROMPT.format(word=text),
        config=GENERATION_CONFIG.model_copy(
            update={
                "response_mime_type": "application/json",
                "response_schema": WordResponse,
            }
        ),
    )

    raw_text = response.text
    if not raw_text:
        raise ValueError("Empty response from Gemini")

    try:
        data = json.loads(raw_text)
        result = WordResponse(**data)
        return result.answer, result.should_search_image
    except Exception:
        logger.warning("Error parsing JSON response; returning raw text", exc_info=True)
        return raw_text, False
