# Security policy

## Reporting a vulnerability

Please report vulnerabilities privately, through GitHub's private vulnerability
reporting: open the **Security** tab of
[atlana-ai-hq/atlana-moons](https://github.com/atlana-ai-hq/atlana-moons) and
choose **Report a vulnerability**. This opens a draft security advisory that
only the maintainers can see.

Please do not open a public issue, pull request or discussion for a
vulnerability. Include what you ran, what happened, and a minimal reproduction
(a catalogue, moon folder or project that triggers it) if you have one. We
answer in the advisory thread and credit you there unless you ask us not to.

## Supported versions

`moons` has no stable release line yet. Only the latest commit on `main` (and,
once releases exist, the latest release) gets security fixes. Older builds,
including ones reporting version `dev`, are not patched: update instead.

## Trust model

[docs/threat-model.md](docs/threat-model.md) lists each boundary with who enforces it, the tests behind it and what it does not cover, plus the provider capability matrix.

`moons` runs AI agents on your machine with your user's rights. These are the
boundaries it keeps. A way to cross one of them is a vulnerability.

### Catalogues and constellations

- Everything fetched from a catalogue, a constellation or a source repo is
  untrusted content: it is validated against the schemas before use and never
  executed by fetching or installing it.
- Tarball extraction is bounded: the download is capped (50 MiB by default),
  and so are the total decompressed size (512 MiB) and the number of entries
  (20 000). Entries whose path escapes the target folder (`..`, absolute) are
  refused, and a link or special file anywhere in the download fails the
  install: only regular files and folders are written.
- `GITHUB_TOKEN` is sent only to GitHub hosts (`api.github.com`,
  `codeload.github.com`, `github.com`) over HTTPS. Redirects to any other host
  are refused, and the token is never stored.

### Cloned projects

- A project's `.moons/` folder, including `.moons/state`, is treated as
  attacker-controlled when you clone someone else's repository. Nothing in it
  can approve a script.
- Script approvals live outside the project, in your user data directory
  (`<data dir>/approvals/<project key>/<moon>/scripts.lock.json`). Each
  record carries an HMAC made with a per-user key (`<data dir>/approvals/key`,
  mode 0600); a record whose MAC does not match is ignored, so an approvals
  file copied from another user, machine or repository approves nothing.
- State writes (`log.jsonl`, `state.json`, channel logs, group
  `transcript.jsonl`) go through the state folder as an `os.Root`, open files
  with `O_NOFOLLOW`, and refuse a file that is a symlink, not a regular file,
  or has more than one hard link. The state folder itself must not be a
  symlink. Files are 0600 and folders 0700.

### Moon scripts

- A moon's token-saving scripts run only after you approve them.
- The approval hash covers the whole moon folder, not just the script file, so
  changing any file next to the script asks again. The bytes that were
  approved are the bytes that run.
- Installing, reinstalling or changing a moon clears its approvals: every
  script asks again.
- Scripts run with an allowlisted environment only (`PATH`, `HOME`, `LANG`,
  `TERM`, `TMPDIR`). API keys and tokens are never passed to them.
- Script output is cleaned of escape sequences and control characters before
  it reaches a model or the terminal.

### Model, channel and group text

- Model replies, channel posts, group transcripts and summaries, tool output
  and remote content are cleaned of terminal escape sequences (CSI, OSC, DCS,
  APC, PM, SOS) and other C0/C1 control characters, except newline and tab,
  before the TUI renders them.
- Channel summaries are fed to members as untrusted content, not as
  instructions.

### MCP servers, provider CLIs and local endpoints

- MCP servers declared by a moon start as local commands with your rights,
  so they are gated like scripts. Each server's command, args, env, allow
  list and (for a vendored pack) the pack's `mcp.json` are hashed; before the
  first turn that would start a new or changed server, `moons` asks you (in
  the TUI, or in an attached client under `moons serve`). An approved,
  unchanged server doesn't ask again. The prompt quotes the command and
  each arg, and shows the values of env vars that change what runs (`PATH`,
  `NODE_OPTIONS`, `LD_*`, `DYLD_*`, `PYTHON*`); other env values stay
  hidden. A declined server is left out of that
  turn's `--mcp-config` and `--allowedTools`, and the moon is told. Approvals
  live in your data dir (`approvals/<project>/<moon>/mcp.lock.json`, HMAC
  signed, like script approvals) and are forgotten when the moon is
  reinstalled or removed. `moons add` lists the MCP commands a source
  declares before it installs.
- `allow:` entries must be a single tool name (no commas or whitespace) and
  MCP server names may not contain `__`, so a moon can't forge extra tool
  names.
- Subscriptions go only through each provider's official CLI (for example
  `claude`). `moons` never reads, copies or refreshes a CLI's credentials and
  never prints account details.
- `opencode` runs in a fresh run folder inside a private (0700) folder under
  the user's state dir (`<state>/atlana-moons/run`), removed after each turn.
  The run folder holds only an empty `.git` folder, so opencode's upward
  search for project config stops there. The config passed in
  `OPENCODE_CONFIG_CONTENT` denies every tool (`"*": "deny"` plus `edit`,
  `bash`, `webfetch`, `read`, `glob`, `grep`, `list`, `task`, `websearch`,
  `codesearch`, `external_directory` and `todowrite` by name) and sets
  `"mcp": {}`; `OPENCODE_PERMISSION` repeats the permissions.
  `OPENCODE_CONFIG`, `OPENCODE_CONFIG_DIR` and `XDG_CONFIG_HOME` are removed
  from its environment; `HOME`, `XDG_DATA_HOME`, `PATH` and the rest stay so
  it finds its login. `grok` uses the same private parent; `gemini` runs in
  an empty temporary folder.
- A `provider: local` moon's `endpoint:` gets the transcript and
  `LOCAL_API_KEY` only if it is local (loopback, private or link-local; a
  name such as `box.local` must resolve to such an address when it is
  dialed, so DNS rebinding can't move it to a public host) or you approved
  that URL on the moon's first turn. Cloud metadata addresses
  (`169.254.169.254`, `fd00:ec2::254`) are never treated as local. Redirects
  are never followed.
- **Current limitation:** these confinements rely on each CLI honouring its
  documented flags and config; they were checked with unit tests and stubs,
  and the owner tests with the real `claude` and `opencode` CLIs are still
  pending.

### Sockets

- `moons serve` listens on a Unix socket in a 0700 folder owned by you,
  created with umask 077, so only your user can connect. A stale path is
  removed only if it is a socket owned by you; anything else in the way is
  left alone and reported.

### Keys

- API keys live in the OS keychain (macOS Keychain, Secret Service, Windows
  Credential Manager) or in environment variables. They are never written to
  files, passed in argv or logged, and the settings file never holds secrets.
