<p align="center">
  <img src="site/assets/icon-256.png" width="128" height="128" alt="Dan icon">
</p>

<h1 align="center">Dan</h1>

<p align="center"><b>Your coding agent, out loud.</b><br>
Run Claude Code or Codex in a loop. Hear every question, update and result from your Mac's menu bar, and answer with your voice.</p>

<p align="center">
  <a href="https://github.com/redjanym/dan/releases/latest/download/Dan.dmg">Download for Mac</a> ·
  <a href="#install">Install</a> ·
  <a href="#usage">Usage</a> ·
  <a href="docs/PROTOCOL.md">Protocol</a> ·
  <a href="https://redjanym.github.io/dan/">Website</a>
</p>

---

Dan has two parts:

- **`dan`** is a command-line tool that wraps a coding agent (Claude Code, Codex or your own command) and keeps it running in a loop. At the end of each turn the agent writes a short spoken report: a **question**, an **update** or a **verdict**. Progress updates let the agent keep going. Questions and verdicts wait for you.
- **Dan.app** is a menu bar app for macOS. When a report arrives, a small glowing notice drops from the menu bar and reads it aloud, or waits for you to press play. Press the mic (or <kbd>⌃⌥⌘D</kbd>), say your answer, and Dan sends the text back to the agent.

```
 ┌──────────────┐  stream-json   ┌──────────┐  ~/.dan/dan.sock   ┌─────────────┐
 │ Claude Code  │ ─────────────▶ │   dan    │ ─────────────────▶ │   Dan.app   │ 🔊
 │ or Codex     │ ◀───────────── │  (loop)  │ ◀───────────────── │ (menu bar)  │ 🎙
 └──────────────┘  next prompt   └──────────┘   your answer      └─────────────┘
```

Both are free and open source under the MIT license.

## Install

**Menu bar app** (macOS 13 Ventura or later, Apple silicon and Intel):

- Download [**Dan.dmg**](https://github.com/redjanym/dan/releases/latest/download/Dan.dmg) and drag Dan to Applications, or
- `brew install --cask redjanym/tap/dan-app`

**Command line** (macOS and Linux):

```bash
brew install redjanym/tap/dan
```

You can also download an archive from the [latest release](https://github.com/redjanym/dan/releases/latest) and put `dan` on your `PATH`.

`dan` drives an agent CLI that you already have installed and signed in: [Claude Code](https://docs.anthropic.com/en/docs/claude-code) (`claude`) or [Codex](https://github.com/openai/codex) (`codex`).

## Quick start

1. Open Dan.app. A waveform icon appears in the menu bar. The first time you reply by voice, macOS asks for microphone and speech recognition access.
2. Check the setup:

   ```bash
   dan doctor
   ```

3. Start a session in your project:

   ```bash
   dan "add rate limiting to the API and write tests"
   ```

The terminal shows what the agent is doing. When it needs you, Dan.app speaks the question. Answer by voice from the notice or the popover, or type in the terminal. Say or type `stop` to end the session.

## Usage

```
dan [flags] [task...] [-- extra agent args]   start a session (default command)
dan ask [flags] <question...>                 ask the human, print the answer
dan say [flags] <message...>                  speak a message through Dan.app
dan doctor                                    check agents and the app connection
dan version                                   print the version
```

If you leave out the task, Dan asks what to work on.

### Session flags

| Flag | Meaning |
| --- | --- |
| `-a, --agent NAME` | `claude`, `codex` or `custom`. Default: the first one installed. |
| `-m, --model NAME` | Model passed to the agent. |
| `-f, --file PATH` | Read the task from a file. |
| `-C, --dir PATH` | Run the agent in this directory. |
| `-n, --name NAME` | Session name shown in the app. Default: the directory name. |
| `--resume ID` | Continue an existing agent session. Dan prints the ID when a session ends. |
| `--step` | Wait for you after every turn, including progress updates. |
| `--max-auto N` | Autonomous turns in a row before Dan checks in with you (default 20, `0` for no limit). |
| `--yolo` | Let the agent run anything without asking. Claude Code: `--dangerously-skip-permissions`. Codex: `--dangerously-bypass-approvals-and-sandbox`. |
| `--permission-mode M` | Claude Code permission mode (default `acceptEdits`). |
| `--sandbox MODE` | Codex sandbox (default `workspace-write`). |
| `--cmd TEMPLATE` | Command for `--agent custom`, for example `'my-agent --prompt {prompt}'`. |
| `--agent-bin PATH` | Path to the agent executable. `DAN_CLAUDE_BIN` and `DAN_CODEX_BIN` work too. |
| `--no-report-retry` | Don't ask the agent again when it forgets its spoken report. |
| `--socket PATH` | Dan.app socket. Default: `$DAN_SOCKET` or `~/.dan/dan.sock`. |
| `-v, --verbose` | Show the agent's reasoning too. |

Arguments after `--` go straight to the agent, for example `dan "fix the build" -- --add-dir ../shared`.

### While a session runs

- **When the agent is waiting**, whatever you type in the terminal or say in Dan.app is your answer.
- **While the agent is working**, anything you type or say is noted and passed on with the next prompt.
- **`stop`** (or "that's all", "we're done") ends the session after the current turn. <kbd>Ctrl</kbd>+<kbd>C</kbd> stops it immediately. Press it twice to force quit. Either way, and when you close the terminal, the agent and the commands it started are stopped too.
- **If the agent fails**, Dan tells you and waits. Answer `retry` to run the same prompt again, or give new instructions.

Dan works without the app too. It prints each report, you answer in the terminal, and it connects to the app as soon as the app starts.

### Agents

**Claude Code** runs as `claude -p --output-format stream-json`. Dan's instructions go in through `--append-system-prompt`, and the conversation continues with `--resume`.

**Codex** runs as `codex exec --json`, continuing with `codex exec resume <id>`. Codex has no system prompt flag, so Dan puts its instructions in front of the first prompt and adds a short reminder to later ones.

**Custom** agents run through `/bin/sh -c` with your template. `{prompt}` becomes the prompt, safely quoted, and the prompt is also in `$DAN_PROMPT`. Dan reads the command's whole output as the agent's reply:

```bash
dan --agent custom --cmd 'aider --yes --message {prompt}' "rename the user model to account"
```

### How the spoken report works

Dan asks the agent to end every response with a block like this:

```
<dan-report kind="question">
The tests need a database. Should I use SQLite or Postgres? I recommend SQLite.
</dan-report>
```

The block is spoken and removed from what the terminal shows. The instructions keep it short (at most 60 words, no code or paths), and they tell the agent to ask one concrete question and prefer acting over asking. If a response has no block, Dan asks the agent once for just the summary. If that also fails, Dan speaks the response's last paragraph as a question or a verdict, so the loop waits for you instead of carrying on.

### `dan ask` and `dan say`

Any script can talk to you through Dan:

```bash
answer=$(dan ask "Build 412 passed. Deploy to production?")
case "$answer" in
  [Yy]*) ./ship.sh && dan say "Deployed." ;;
  *)     dan say "Okay, holding the release." ;;
esac
```

- `dan ask` speaks the question, waits, and prints the answer on stdout. When the app isn't running it asks in the terminal (question on stderr). Flags: `--name`, `--timeout 10m`, `--no-terminal`, `--kind`. Exit codes: `3` if the app isn't running and there is no terminal fallback, `4` if nobody answered before the timeout.
- `dan say` speaks a one-way message. Flags: `--name`, `--kind update|verdict|question|error`. Exit code `3` if the app isn't running.

For example, to hear when an interactive Claude Code session needs you, add a [hook](https://docs.anthropic.com/en/docs/claude-code/hooks) to `~/.claude/settings.json`:

```json
{
  "hooks": {
    "Notification": [
      { "hooks": [{ "type": "command", "command": "dan say --name claude 'Claude Code needs your attention.'" }] }
    ]
  }
}
```

## The menu bar app

- **Connection status.** The icon is dimmed when no `dan` session is connected. The popover lists connected sessions and what each agent is doing.
- **Notices.** A glowing pill drops from the menu bar for each message and hides after a few seconds. It never takes focus from the app you are using. Hovering keeps it open.
- **Playback.** With *Play messages as they arrive* on (the default), messages are spoken right away. Otherwise they wait with a play button, and the icon turns pink until you've heard them.
- **Calls.** While another app uses the microphone, Dan holds playback and shows the notice instead.
- **Replying.** Use the mic button on the notice or in the popover, or press the global shortcut (default <kbd>⌃⌥⌘D</kbd>). Dan sends your reply when you pause. You can also type a reply in the popover.
- **Several sessions.** Each message is tied to its session, and a reply goes to the session that asked. With more than one session connected, Dan says which project is talking.

Settings (the gear in the popover, or right-click the icon and choose Settings…) cover the voice, speech rate, pause length, recognition language, shortcut, notice duration, an optional screen-edge glow, and launching at login.

For the most natural speech, download a Premium or Enhanced voice in **System Settings › Accessibility › Spoken Content › System Voice › Manage Voices**, then choose it in Dan's settings.

### If voice replies don't work

When Dan can't listen, the notice says why and its gear button opens the System Settings pane that fixes it. The usual causes:

- **Dan isn't allowed to use the microphone or speech recognition.** Turn Dan on in **System Settings › Privacy & Security › Microphone** and **› Speech Recognition**, then try again.
- **Dictation is off.** Speech recognition needs it on (**System Settings › Keyboard › Dictation**). On a work Mac, your organization may block it, and the notice then says speech recognition is restricted.
- **Dan hears only silence.** Pick the right input in **System Settings › Sound › Input** and check that its level moves when you speak.

To see what happened step by step, run this in Terminal, then reply by voice:

```bash
log stream --predicate 'subsystem == "io.github.redjanym.dan"' --level debug
```

## Privacy

- `dan` and Dan.app talk over a Unix socket at `~/.dan/dan.sock`. Only your user can open it (mode `0600` in a `0700` folder). The app also turns away connections from other users, and `dan` refuses a socket that isn't yours, so this holds if you move the socket with `DAN_SOCKET`. Nothing listens on the network.
- Speech recognition uses Apple's Speech framework and requires on-device recognition whenever your Mac supports it. Speech is synthesized on your Mac.
- Dan has no server, account, analytics or telemetry. Your agent sees the text of your answers, as if you had typed them.

## Development

```
cli/        Go command-line tool (no dependencies)
  cmd/dan/            entry point and subcommands
  internal/agent/     Claude Code, Codex and custom adapters
  internal/loop/      the conversation loop
  internal/report/    report extraction and agent instructions
  internal/bridge/    socket client with reconnects
  internal/proto/     wire protocol
app/        Swift package
  Sources/DanKit/     protocol, socket server and inbox (cross-platform, tested)
  Sources/DanApp/     the menu bar app (AppKit + SwiftUI)
  scripts/build-app.sh  builds, signs and packages Dan.app
protocol/   JSON fixtures shared by the Go and Swift tests
site/       landing page (GitHub Pages)
scripts/    Homebrew formula and cask generators
docs/       protocol and release notes
```

CLI:

```bash
cd cli
go test -race ./...
go run ./cmd/dan --help
```

App (on macOS with Xcode 16 or later):

```bash
cd app
swift test
./scripts/build-app.sh   # → app/build/Dan.app, Dan.dmg, Dan.zip
open build/Dan.app
```

`swift test` also runs on Linux for the `DanKit` library.

Try the CLI without spending tokens by pointing it at a fake agent:

```bash
cat > /tmp/fake-claude <<'SH'
#!/bin/sh
cat <<'JSON'
{"type":"system","subtype":"init","session_id":"demo"}
{"type":"result","subtype":"success","session_id":"demo","result":"All done.\n<dan-report kind=\"question\">Want me to open a pull request?</dan-report>"}
JSON
SH
chmod +x /tmp/fake-claude
DAN_CLAUDE_BIN=/tmp/fake-claude go run ./cmd/dan "hello"
```

The wire protocol is documented in [docs/PROTOCOL.md](docs/PROTOCOL.md), and releases in [docs/RELEASING.md](docs/RELEASING.md).

## License

[MIT](LICENSE)
