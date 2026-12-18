# ginpachi-bot (v3 Go)

Telegram-бот для пояснення японських слів українською (система Коваленка). Написаний на чистому Go stdlib (**0 зовнішніх залежностей**: прямі REST-запити до Telegram, Vertex AI, Firestore, Custom Search і GCE Metadata Server) та зібраний у статичний `FROM scratch` контейнер для мінімального cold start на Google Cloud Run.

## Команди

- `/word <слово>` або `/ex <слово>` — пояснення японського слова (також працює у відповідь на повідомлення або цитату)
- `/profile` — статистика та денний ліміт
- `/help` — довідка
- Адмін-команди: `/setup` (оновити команди й вебхук), `/top_users`, `/top_users_today`, `/top_chats`, `/set_role`, `/send_mail`

## Локальний запуск і перевірка

Потрібен Go 1.27+:

```bash
go vet ./...
go test ./...
```

Запуск локально (потрібні env-змінні з `.env`, `SET_WEBHOOK_ON_STARTUP=true` для `ngrok` і `GOOGLE_APPLICATION_CREDENTIALS=/path/to/key.json` або `gcloud auth login`):

```bash
go run ./cmd/bot
```

## Змінні оточення

| Змінна | Призначення |
| :--- | :--- |
| `BOT_TOKEN` | Токен Telegram-бота |
| `GOOGLE_GENAI_USE_VERTEXAI` | `true` для викликів Gemini через Vertex AI (postpay через GCP Billing) |
| `GOOGLE_CLOUD_PROJECT`, `GOOGLE_CLOUD_LOCATION` | GCP-проєкт і локація для Vertex AI (`global`) |
| `GEMINI_MODEL` | Модель Gemini (за замовчуванням `gemini-3-flash-preview`) |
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

[`Dockerfile`](Dockerfile) збирає статичний бінарник (`CGO_ENABLED=0`) у `FROM scratch` (~8–9 MB). Пуш у `master` автоматично запускає Cloud Build і деплоїть нову ревізію `ginpachi-bot` (`europe-west1`).
