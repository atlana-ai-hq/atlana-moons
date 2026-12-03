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
- Confinement (US-19): the CLI runs in a fresh folder inside a private 0700
  parent under the user's state dir (`<state>/atlana-moons/run`, not the shared
  system temp dir), removed after the turn. The folder holds only an empty
  `.git` folder so opencode's upward search for `opencode.json` / `.opencode/`
  stops there. The run gets
  `OPENCODE_CONFIG_CONTENT={"permission":{"*":"deny","edit":"deny","bash":"deny","webfetch":"deny","read":"deny","glob":"deny","grep":"deny","list":"deny","task":"deny","websearch":"deny","codesearch":"deny","external_directory":"deny","todowrite":"deny"},"mcp":{}}`
  and `OPENCODE_PERMISSION` set to the same permissions. `OPENCODE_CONFIG`,
  `OPENCODE_CONFIG_DIR` and `XDG_CONFIG_HOME` are removed from the environment
  (so no other config file or folder is merged in, including user-global MCP
  servers); the rest (`HOME`, `XDG_DATA_HOME`, `PATH`, ...) is inherited so
  opencode finds its login. **Not confirmed with a real opencode:** that both
  variables are honoured, that `"*"` covers every tool, and that `.git` stops
  the config search in the installed version (owner test pending).
- **Not confirmed:** the JSON event shapes (`step_start`, `text`, `tool_use`,
  `step_finish` with `tokens` and `cost`, `error`) follow opencode's message
  parts; the fixtures in `internal/provider/opencodecli/testdata` are written
  by hand. Unknown event types are ignored; a non-JSON line is a
  `stream_parse_error`.
