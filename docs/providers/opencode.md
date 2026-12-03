# opencode: the `opencode-cli` driver

Checked on 2026-12-01 with opencode 1.18.31, reading only `--help` output and
running `opencode --version` and `opencode providers list` (no turn was run).

## Check
- `opencode --version` gives the version.
- `opencode providers list` (alias `auth list`) prints the stored credentials and
  the provider env vars it found. Only the counts are read ("N credentials",
  "N environment variables"); provider names and paths are never shown. Zero of
  both means `not_logged_in`. The logged-out output is recorded; the logged-in
  layout is written by hand from the same format (not confirmed).

## Stream
`opencode run --format json --pure [-m provider/model]`, all confirmed in
`opencode run --help`.
- **Not confirmed:** the prompt is sent on stdin. Help documents the message only
  as positional arguments; opencode reads piped stdin into the message, but that
  is from its source, not `--help`.
- There is no system prompt flag: the system text goes at the top of the prompt.
- Confinement (US-19): the CLI runs in an empty temporary folder, removed after
  the turn, with `OPENCODE_CONFIG_CONTENT={"permission":{"edit":"deny","bash":"deny","webfetch":"deny"}}`
  and `OPENCODE_PERMISSION` set to the same rules; the rest of the environment is
  inherited so opencode finds its login. **Not confirmed with a real opencode:**
  that both variables are honoured by the installed version (owner test pending).
- **Not confirmed:** the JSON event shapes (`step_start`, `text`, `tool_use`,
  `step_finish` with `tokens` and `cost`, `error`) follow opencode's message
  parts; the fixtures in `internal/provider/opencodecli/testdata` are written
  by hand. Unknown event types are ignored; a non-JSON line is a
  `stream_parse_error`.
