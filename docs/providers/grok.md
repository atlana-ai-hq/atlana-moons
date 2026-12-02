# Grok: the `grok-cli` driver (US-2 spike)

**Decision:** the Grok CLI streams headless, so `grok-cli` implements Check and
Stream. API-key mode (`xai-api`) stays available as the alternative.

## How it was checked
On 2026-12-01, with `grok 1.0.97 (945b2101f8a1) [stable]`, only `grok --help`,
`grok help`, `grok <subcommand> --help`, `grok --version` and
`grok version --json` were run. Nothing that spends usage was run, so no real
turn was recorded: the fixtures in `internal/provider/grokcli/testdata` are
written by hand.

## Confirmed in `--help`
| Flag | Help text | Use |
| --- | --- | --- |
| `--prompt-file <PATH>` | Single-turn prompt from a file | the prompt (a 0600 temp file, removed after the run; never argv) |
| `--output-format streaming-messages-json` | NDJSON in the Anthropic Messages API wire format | the stream we parse |
| `--include-partial-messages` | Emit incremental text and thinking deltas alongside whole messages | text deltas |
| `--system-prompt-file <PATH>` | Override the agent's system prompt with the text of a file | the moon's system prompt |
| `-m, --model <MODEL>` | Model ID to use | `model:` from moon.yaml |
| `--no-memory`, `--no-subagents`, `--disable-web-search` | | keep a moon to its moon.yaml |

Other formats exist (`stream-json` with `system`/`assistant`/`tool_call`/`result`
lines, and `streaming-json` with ACP updates); `streaming-messages-json` was
picked because its shape is a public spec shared with the anthropic-api driver.

## Not confirmed
- **Event shapes.** We assume the lines are Messages API events
  (`message_start`, `content_block_delta`, `message_delta`, `message_stop`,
  `error`). The parser also accepts whole `{"type":"message"}` objects in case
  grok prints them beside the deltas. Re-record the fixtures from a real run.
- **`--prompt-file` without `-p`.** Help lists it as a single-turn prompt on
  its own; it is not confirmed that it needs no `-p`.
- **Login status.** grok has `login` and `logout` but no status command, so
  `Check` reports an installed CLI as `connected` from `grok --version` alone.
  A logged-out CLI fails on the first turn, and its stderr ("not logged in",
  "grok login", "sign in", "unauthorized") is mapped to `provider_not_logged_in`.
  `grok usage --json` might tell, but it needs Grok's background service and
  was not run.
- **Minimum version.** Unknown; no version gate yet.
- **Permission prompts.** Tools arrive in US-5; the headless permission flow
  (`--permission-mode`) was not studied.
