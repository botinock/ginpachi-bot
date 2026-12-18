from typing import Any

MODEL_NAME = "gemini-3-flash-preview"

GENERATION_CONFIG: dict[str, Any] = {
    # Низька температура для детермінованих, фактичних відповідей
    "temperature": 0.1,
    # Обмеження довжини виводу, щоб запобігти 'Chain-of-Thought' та зайвому тексту
    "maxOutputTokens": 500,
    "thinkingConfig": {
        "thinkingBudget": 0,
    },
    "responseMimeType": "application/json",
    "responseSchema": {
        "type": "OBJECT",
        "properties": {
            "answer": {"type": "STRING"},
            "should_search_image": {"type": "BOOLEAN"},
        },
        "required": ["answer", "should_search_image"],
    },
}
