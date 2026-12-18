# AGENTS.md

Telegram bot written in zero-dependency Go stdlib (direct REST to Telegram, Vertex AI, Firestore, Google Custom Search, and GCE Metadata Server), packaged as a static binary on `FROM scratch` for Google Cloud Run (`europe-west1`) via Cloud Build.

## Commands

```bash
gofmt -w cmd internal
go vet ./...
go test ./...
```

Cross-compile Linux binary check (no Docker needed):

```powershell
$env:CGO_ENABLED="0"; $env:GOOS="linux"; $env:GOARCH="amd64"
go build -trimpath -ldflags="-s -w" -o $env:TEMP\ginpachi-bot ./cmd/bot
```

## Rules & Invariants

- **Public repository:** never commit `.env`, service account `.json` files, API keys, tokens, project IDs, or local scripts. Audit `git status` and `git diff` before every commit.
- **Pre-push gate:** `gofmt`, `go vet ./...`, and `go test ./...` must all pass before committing or pushing.
- **Zero external dependencies:** keep `go.mod` strictly stdlib-only. Auth uses GCE Metadata Server on Cloud Run and stdlib RS256 JWT signing (`GOOGLE_APPLICATION_CREDENTIALS`) / `gcloud` locally.
- **Cloud Run serverless behavior:**
  - Process Telegram updates synchronously inside the `POST /webhook` handler — never fire-and-forget goroutines, otherwise Cloud Run throttles CPU immediately after HTTP `200`.
  - Keep `SET_WEBHOOK_ON_STARTUP=false` on Cloud Run; use admin `/setup` after deploy when webhook/commands change.
- **LLM / Vertex AI:** production uses Vertex AI (`GOOGLE_GENAI_USE_VERTEXAI=true`, `GOOGLE_CLOUD_PROJECT`, `GOOGLE_CLOUD_LOCATION=global`). Do not modify prompt or model config unless explicitly requested.
- **PowerShell + `gcloud`:** always quote `'--update-env-vars=K1=V1,K2=V2'` in PowerShell so commas are not split into arrays.
- **Docs style:** keep docs and README concise and factual; avoid verbose filler.
