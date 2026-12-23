# Manual test: the MVP end to end

A hands-on check of every MVP story (US-1 to US-9), in about 30 minutes. Each step says what to do and what you should see. Tick the boxes as you go; anything that doesn't match is a bug worth filing.

It uses your own logins and spends a little subscription usage (a few cents).

## 0. Set up

You need Go, the `claude` CLI logged in, and the `grok` CLI logged in. `atlana` on your PATH is optional (step 5).

```bash
cd atlana-moons
go install ./cmd/moons
export T=$(mktemp -d) && cd "$T"     # a throwaway project
mkdir -p .moons && cp -R "$OLDPWD/examples/." .moons/
```

Add a Grok moon and a small budget for the budget test:

```bash
mkdir -p .moons/moons/moon-g && cat > .moons/moons/moon-g/moon.yaml <<'EOF'
apiVersion: moons/v1
name: moon-g
provider: grok
context:
  max_tokens: 60000
goals:
  purpose: Builds the frontend of a small web app.
  tasks:
    - Keep changes simple
channels: ["#frontend"]
EOF
sed -i.bak 's/max_tokens_per_session: 300000/max_tokens_per_session: 3000/' .moons/moons/moon-b-dev/moon.yaml
```

## 1. Login (US-1, US-2)

```bash
moons login
moons --lang pt-BR login
```

- [ ] `claude` and `grok` show `connected` in `subscription` mode; `api_key` rows say how to add a key.
- [ ] The pt-BR run shows the same table in Portuguese.
- [ ] No email, organization or token appears anywhere.

Optional, API keys:

```bash
echo "not-a-real-key" | moons login --api-key xai
```

- [ ] It fails with xAI's own error, the key is not echoed, and `moons login` still shows `grok api_key not_logged_in`.

`moons logout claude` then `moons login`:

- [ ] Claude shows `disconnected` ("run `moons login claude` to use it again"); `claude` itself is still logged in. Run `moons login claude` and it is `connected` again.

## 2. Moon files (US-3)

```bash
moons validate .moons
moons ls
echo "colour: blue" >> .moons/moons/moon-g/moon.yaml && moons validate .moons; echo "exit $?"
sed -i.bak '/colour: blue/d' .moons/moons/moon-g/moon.yaml
```

- [ ] `ok: 3 moon(s) valid`, and `ls` lists moon-a-ui, moon-b-dev and moon-g with their providers.
- [ ] The broken file gives exit `2`, `1 error(s)` and the line `…/moon-g/moon.yaml: additional properties 'colour' not allowed`. (Errors inside a field read `file:field: message`; an unknown top-level field has no field name.)

## 3. Chat with one moon (US-4)

Run `moons`. Select **moon-a-ui** (Ctrl+N / Ctrl+P).

1. Type `Say hello in five words.` and press Enter.
   - [ ] The reply streams in, the status bar counts tokens.
2. Ask `Count from 1 to 300, one per line.` and press **Esc** while it streams.
   - [ ] The reply stops, a `cancelled` note shows, the moon goes back to `idle` within a few seconds.
3. Alt+Enter adds a new line in the prompt; PgUp/PgDn scroll.

## 4. Scripts before the model (US-6)

Still on **moon-a-ui**, ask `Any lint errors?` (the `lint-ui` script runs on lint questions).

- [ ] The first time, moons asks you to approve the script. Type a few letters: they go to the prompt and answer nothing. Press Tab, then `y`.
- [ ] A note shows the script ran. There is no eslint here, so it fails, and the moon answers from that short error output instead of crashing.
- [ ] Edit `.moons/moons/moon-a-ui/scripts/lint-ui.sh` (add a comment), ask again: it asks for approval again.

## 5. Tools allowlist (US-5)

Select **moon-b-dev** (it may use only `validate` and `status` from the `atlana` MCP server).

Ask `Use your tools to validate the packs in this folder.`

- [ ] With `atlana` installed: a tool call block (`mcp__atlana__validate`) and its result appear in the chat.
- [ ] Without `atlana`: a warning says the server failed to start, and the moon still answers.
- [ ] With `atlana` installed, ask `Use the atlana doctor tool.` (`doctor` is not in its `allow` list): an approval prompt shows the tool and its input. Press Tab, then `n`: the moon says it was denied. Ask again and press Tab, then `y`: the tool runs and its result shows.

## 6. Budget (US-6)

Keep talking to **moon-b-dev** (budget 3000 tokens) until the status bar meter passes the limit.

- [ ] The reply that was streaming finishes; the next message is held and the moon shows `$` / `budget_exceeded` with a prompt to raise or end.
- [ ] `/budget 20000` raises it and the held message is sent.
- [ ] `/budget end` stops the session at its budget.

## 7. Channels (US-7)

Select **#frontend** in the sidebar (or type `/channel #frontend`).

- [ ] The tab shows the channel's purpose and members (all three moons).
- [ ] Type a message and press Enter: it appears as posted by `user`.
- [ ] Go to **moon-g** and ask `What was just said in #frontend?`: it knows, from the channel summary.
- [ ] `/invite @nobody #frontend` shows an error; `/channel #nope` shows an error.

## 8. A group between Claude and Grok (US-8)

From any moon, type:

```
/group "Should the settings page use tabs or one long scroll on mobile? Agree on one." @moon-a-ui @moon-g #frontend --max-turns 4
```

- [ ] A group tab opens under **Groups**; the moons alternate and their replies stream live.
- [ ] The status bar shows `turn N/4 · tokens …`.
- [ ] It ends either with `Resolved: …` (both agreed) or at the limit with "Type /extend [turns] to continue or /close to end it". Try `/extend 2`, then `/close`.

Restart check: open another group, quit with Ctrl+C mid-discussion, run `moons` again.

- [ ] The group is still there, marked `open (paused)`; `/resume` continues it.

## 9. The decision (US-9)

After a group closes:

- [ ] A **Decision summary** (decision, next steps, open points, tokens used) shows at the end of the group tab.
- [ ] **#frontend** has a `group · group_decision` message with the same summary.
- [ ] Typing in the closed group only shows "its history is read-only".
- [ ] Quit and reopen `moons`: the closed group and its summary are still there.

Retry check: open a group whose first member is moon-a-ui, let it take a turn, then turn off your network and type `/close`. The summary call fails, and you should see "The summary failed … type /summarize to retry". Turn the network back on, select the group and type `/summarize`.

- [ ] The summary appears and is posted to #frontend.

## 10. Clean up

```bash
cd ~ && rm -rf "$T"
```

Logs are in `~/.local/state/atlana-moons/moons.log` if something went wrong; attach the relevant lines when you file a bug (they never contain keys).

## Automated live checks

The same flows have opt-in tests against the real CLIs:

```bash
go test -tags live -run TestLive -v ./internal/tui            # chat, compaction, cancel (Claude)
go test -tags live -run TestLiveGroup -v ./internal/cli       # Claude + Grok group and summary
```
