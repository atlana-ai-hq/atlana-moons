# API keys: `anthropic-api` and `xai-api`

- `moons login --api-key anthropic` (or `claude`) and `moons login --api-key xai`
  (or `grok`) read the key from stdin with no echo on a terminal (plain stdin
  when piped), test it with `GET /v1/models` (spends no tokens), and only then
  store it in the OS keychain (service `atlana-moons`, one account per API).
  A rejected key shows the provider's own message and is not stored.
- `ANTHROPIC_API_KEY` and `XAI_API_KEY` are used when the keychain has no key
  (CI, headless). `moons logout <provider>` also removes the stored key.
- Keys are read at call time and never written to files, argv or logs; error
  messages and the log file go through `auth.Redact`. On macOS go-keyring hands
  the key to `/usr/bin/security` on stdin, not argv.
- Streaming: Anthropic `POST /v1/messages` (SSE) and xAI
  `POST /v1/chat/completions` (SSE, `stream_options.include_usage`).
  429 and 5xx are retried after 2, 4 and 8 s; quota errors are not retried.
- Chat-only in the MVP: `tools.mcp` is ignored for `auth: api_key` moons.
- Default models when moon.yaml names none: `claude-sonnet-5-5` and `grok-4`
  (assumption; keep them current).
