from types import SimpleNamespace
from unittest.mock import AsyncMock

import pytest
from google.genai.errors import ClientError

from llm.answer import write_answer


def _fake_client(generate_mock: AsyncMock) -> SimpleNamespace:
    return SimpleNamespace(models=SimpleNamespace(generate_content=generate_mock))


async def test_write_answer_parses_valid_json() -> None:
    response = SimpleNamespace(text='{"answer": "猫 [ねこ] – Кіт", "should_search_image": true}')
    client = _fake_client(AsyncMock(return_value=response))

    answer, should_search = await write_answer(client, "猫")  # type: ignore[arg-type]

    assert answer == "猫 [ねこ] – Кіт"
    assert should_search is True


async def test_write_answer_falls_back_on_invalid_json() -> None:
    response = SimpleNamespace(text="plain fallback text")
    client = _fake_client(AsyncMock(return_value=response))

    answer, should_search = await write_answer(client, "猫")  # type: ignore[arg-type]

    assert answer == "plain fallback text"
    assert should_search is False


async def test_write_answer_raises_on_empty_response() -> None:
    response = SimpleNamespace(text=None)
    client = _fake_client(AsyncMock(return_value=response))

    with pytest.raises(ValueError, match="Empty response"):
        await write_answer(client, "猫")  # type: ignore[arg-type]


async def test_write_answer_does_not_retry_client_error() -> None:
    err = ClientError(402, {"error": {"code": 402, "message": "depleted"}})
    generate = AsyncMock(side_effect=err)
    client = _fake_client(generate)

    with pytest.raises(ClientError):
        await write_answer(client, "猫")  # type: ignore[arg-type]

    assert generate.await_count == 1
