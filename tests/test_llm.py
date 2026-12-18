from types import SimpleNamespace
from unittest.mock import AsyncMock

import pytest

from llm.answer import GeminiAPIError, write_answer


def _fake_client(generate_mock: AsyncMock) -> SimpleNamespace:
    return SimpleNamespace(generate_content=generate_mock)


async def test_write_answer_parses_valid_json() -> None:
    client = _fake_client(
        AsyncMock(return_value='{"answer": "猫 [ねこ] – Кіт", "should_search_image": true}')
    )

    answer, should_search = await write_answer(client, "猫")  # type: ignore[arg-type]

    assert answer == "猫 [ねこ] – Кіт"
    assert should_search is True


async def test_write_answer_falls_back_on_invalid_json() -> None:
    client = _fake_client(AsyncMock(return_value="plain fallback text"))

    answer, should_search = await write_answer(client, "猫")  # type: ignore[arg-type]

    assert answer == "plain fallback text"
    assert should_search is False


async def test_write_answer_raises_on_empty_response() -> None:
    client = _fake_client(AsyncMock(return_value=""))

    with pytest.raises(ValueError, match="Empty response"):
        await write_answer(client, "猫")  # type: ignore[arg-type]


async def test_write_answer_does_not_retry_client_error() -> None:
    generate = AsyncMock(side_effect=GeminiAPIError(402, "depleted"))
    client = _fake_client(generate)

    with pytest.raises(GeminiAPIError):
        await write_answer(client, "猫", retry_delay=0.0)  # type: ignore[arg-type]

    assert generate.await_count == 1


async def test_write_answer_retries_server_error_then_succeeds() -> None:
    generate = AsyncMock(
        side_effect=[
            GeminiAPIError(503, "unavailable"),
            '{"answer": "桜 [さくら] – Сакура", "should_search_image": true}',
        ]
    )
    client = _fake_client(generate)

    answer, should_search = await write_answer(client, "桜", retry_delay=0.0)  # type: ignore[arg-type]

    assert answer == "桜 [さくら] – Сакура"
    assert should_search is True
    assert generate.await_count == 2
