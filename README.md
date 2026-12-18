# ginpachi-bot

Telegram-бот для пояснення японських слів українською (система Коваленка). Побудований повністю на чистому `aiohttp` + stdlib (прямі REST-запити до Telegram, Vertex AI, Firestore і GCE Metadata Server — без важких SDK у проді). Працює у webhook-режимі на Google Cloud Run.

## Команди

- `/word <слово>` або `/ex <слово>` — пояснення японського слова (також працює у відповідь на повідомлення або цитату)
- `/profile` — статистика та денний ліміт
- `/help` — довідка
- Адмін-команди: `/setup` (оновити команди й вебхук), `/top_users`, `/top_users_today`, `/top_chats`, `/set_role`, `/send_mail`

## Локальний запуск

Потрібні Python 3.13+ і [`uv`](https://docs.astral.sh/uv/):

```bash
uv sync
uv run --env-file .env python src/main.py
```

Для локального запуску з `ngrok` вистав у `.env` змінну `SET_WEBHOOK_ON_STARTUP=true` та `GOOGLE_APPLICATION_CREDENTIALS=/path/to/key.json` (або `gcloud auth application-default login`).

## Перевірка коду

```bash
uv run ruff check src tests
uv run ruff format --check src tests
uv run ty check src
uv run pytest
```

## Змінні оточення

| Змінна | Призначення |
| :--- | :--- |
| `BOT_TOKEN` | Токен Telegram-бота |
| `GOOGLE_GENAI_USE_VERTEXAI` | `true` для викликів Gemini через Vertex AI (postpay через GCP Billing) |
| `GOOGLE_CLOUD_PROJECT`, `GOOGLE_CLOUD_LOCATION` | GCP-проєкт і локація для Vertex AI (`global`) |
| `GEMINI_API_KEY` | Ключ Google AI Studio (тільки якщо не використовується Vertex AI) |
| `ADMIN_ID` | Telegram ID адміністратора |
| `HOST`, `PORT` | Хост і порт вебсервера (`0.0.0.0`, `8080`) |
| `BASE_URL`, `WEBHOOK_PATH`, `WEBHOOK_SECRET_TOKEN` | Параметри Telegram webhook |
| `SET_WEBHOOK_ON_STARTUP` | `true` для автореєстрації вебхука при старті (на Cloud Run тримати `false`) |
| `NOTIFY_ADMIN_ON_LIFECYCLE` | `true` для сповіщень адміну про старт/зупинку (дефолт `false`) |
| `FIRESTORE_PROJECT_ID`, `FIRESTORE_DATABASE_ID` | Проєкт і БД Firestore |
| `USERS_COLLECTION`, `CHATS_COLLECTION` | Назви колекцій Firestore |
| `IMAGE_API_KEY`, `IMAGE_CX` | Google Custom Search API для пошуку зображень (опціонально) |

## Деплой (Cloud Run)

Пуш у `master` автоматично збирає [`Dockerfile`](Dockerfile) через Cloud Build і деплоїть нову ревізію `ginpachi-bot` (`europe-west1`). Після деплою за потреби виклич `/setup` у боті, щоб оновити команди та `allowed_updates` вебхука.
