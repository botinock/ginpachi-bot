# AGENTS.md

Telegram bot (pure `aiohttp` webhook, `google-genai` via Vertex AI, Firestore) deployed to Google Cloud Run (`europe-west1`) via Cloud Build on push to `master`.

## Commands

```bash
uv sync
uv run ruff check src tests
uv run ruff format --check src tests
uv run ty check src
uv run pytest
```

Run locally with ngrok (needs `.env` + `SET_WEBHOOK_ON_STARTUP=true` + ADC/`GOOGLE_APPLICATION_CREDENTIALS`):

```bash
uv run --env-file .env python src/main.py
```

## Rules & Invariants

- **Public repository:** never commit `.env`, service account `.json` files, API keys, tokens, project IDs, or local scripts. Audit `git status` and `git diff` before every commit.
- **Pre-push gate:** `ruff check`, `ruff format --check`, `ty check`, and `pytest` must all pass before committing or pushing.
- **Cloud Run serverless behavior:**
  - Process Telegram updates synchronously inside `webhook_handler` in `src/main.py` — never fire-and-forget background tasks, otherwise Cloud Run throttles CPU immediately after HTTP `200`.
  - Keep heavy clients (`google.genai`, `google.cloud.firestore`, `pydantic` models) lazily imported so container cold start only imports `aiohttp` + stdlib.
  - Keep `SET_WEBHOOK_ON_STARTUP=false` on Cloud Run to avoid blocking cold starts; use the admin `/setup` command after deploy if webhook/commands change.
- **LLM / Vertex AI:** production uses Vertex AI (`GOOGLE_GENAI_USE_VERTEXAI=true`, `GOOGLE_CLOUD_PROJECT`, `GOOGLE_CLOUD_LOCATION=global`). Do not modify prompt or model config unless explicitly requested.
- **PowerShell + `gcloud`:** always quote `'--update-env-vars=K1=V1,K2=V2'` in PowerShell so commas are not split into arrays.
- **Docs style:** keep docs and README concise and factual; avoid verbose filler.
