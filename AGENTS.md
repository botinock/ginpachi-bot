# AGENTS.md

Telegram bot built on pure `aiohttp` + stdlib (zero heavy SDKs in production: direct REST to Telegram, Vertex AI, Firestore, and GCE Metadata Server) deployed to Google Cloud Run (`europe-west1`) via Cloud Build on push to `master`.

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
- **Minimal runtime dependencies:** keep production `dependencies` in `pyproject.toml` limited to `aiohttp` (no `aiogram`, `google-genai`, `google-cloud-firestore`, `pydantic`, `grpcio`). Auth uses Cloud Run Metadata Server in prod and `google-auth` (`dev` group) locally.
- **Cloud Run serverless behavior:**
  - Process Telegram updates synchronously inside `webhook_handler` in `src/main.py` — never fire-and-forget background tasks, otherwise Cloud Run throttles CPU immediately after HTTP `200`.
  - Keep `SET_WEBHOOK_ON_STARTUP=false` on Cloud Run to avoid blocking cold starts; use the admin `/setup` command after deploy if webhook/commands change.
- **LLM / Vertex AI:** production uses Vertex AI (`GOOGLE_GENAI_USE_VERTEXAI=true`, `GOOGLE_CLOUD_PROJECT`, `GOOGLE_CLOUD_LOCATION=global`). Do not modify prompt or model config unless explicitly requested.
- **PowerShell + `gcloud`:** always quote `'--update-env-vars=K1=V1,K2=V2'` in PowerShell so commas are not split into arrays.
- **Docs style:** keep docs and README concise and factual; avoid verbose filler.
