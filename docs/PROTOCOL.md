# Dan wire protocol (version 1)

The `dan` CLI and Dan.app talk over a Unix domain socket using newline-delimited JSON. This document is the reference for both implementations: `cli/internal/proto` (Go) and `app/Sources/DanKit` (Swift). The example lines in [`protocol/fixtures`](../protocol/fixtures) are decoded by the tests on both sides.

## Transport

- **Socket:** `$DAN_SOCKET` if set, otherwise `~/.dan/dan.sock`.
- **Server:** Dan.app listens. It creates `~/.dan` with mode `0700` and the socket with mode `0600`, and it closes any connection whose peer runs as a different user, so only the same user can connect even when the socket is placed in a shared directory. A second app instance finds the socket alive and refuses to start. A stale socket left by a crash is replaced. Anything else at that path is left alone and the app reports an error.
- **Clients:** each `dan` session, `dan ask` and `dan say` opens one connection. Sessions reconnect on their own (backoff from 250 ms to 3 s) if the app quits or starts later. Replies become prompts for the agent, so `dan` connects only to a socket owned by the user running it and reports anything else as untrusted.
- **Framing:** one JSON object per line, UTF-8, terminated by `\n`. Empty lines are ignored and a trailing `\r` is stripped. A line longer than 1 MiB is a protocol error and closes the connection.
- **Unknown fields** must be ignored, and so must unknown `type` values. Absent optional fields are omitted, not sent as `null`.

## Envelope

Every line has the same shape. Only `type` is required. Which other fields appear depends on the type.

| Field | Type | Used by | Meaning |
| --- | --- | --- | --- |
| `type` | string | all | `hello`, `welcome`, `message`, `status`, `resolved`, `reply`, `ping`, `pong`, `bye` |
| `v` | int | hello, welcome | Protocol version, currently `1` |
| `id` | string | message, resolved, reply | Message ID, unique within the connection |
| `session` | object | hello | `{ "id", "agent", "name", "cwd", "pid" }` |
| `client` | string | hello | Client name and version, for example `dan-cli/0.3.0` |
| `app` | string | welcome | App name and version, for example `Dan/0.3.0` |
| `kind` | string | message | `question`, `update`, `verdict` or `error` |
| `title` | string | message | Optional short title |
| `text` | string | message, reply | What to speak (message) or what the human said (reply) |
| `detail` | string | message | Optional longer text shown in the app, never spoken |
| `expects_reply` | bool | message | The sender is waiting for an answer to this message |
| `in_reply_to` | string | reply | The `id` of the message being answered, if any |
| `source` | string | reply | `voice`, `text` (typed in the app) or `terminal` |
| `state` | string | status | `working`, `waiting` or `idle` |
| `note` | string | status | Short description of the current activity, for example `Bash: npm test` |
| `by` | string | resolved | Who resolved the message, for example `terminal` |

## Types

### CLI → app

**`hello`**: the first line on every connection.

```json
{"type":"hello","v":1,"session":{"id":"s-3f9a1c","agent":"claude","name":"my-app","cwd":"/Users/ada/code/my-app","pid":4242},"client":"dan-cli/0.1.0"}
```

`session.id` identifies the session across reconnects, so the app can attach new messages to the existing session instead of creating a new one.

**`message`**: something for the human.

```json
{"type":"message","id":"m-1","kind":"question","text":"The tests need a database. Should I use SQLite or Postgres? I recommend SQLite.","detail":"I looked at the repository and there is no database configured yet…","expects_reply":true}
```

- `text` is already written for speech: short, plain sentences with no markdown, code or URLs.
- `kind` drives the notice's color and headline. `question` and `error` usually set `expects_reply`. `update` and `verdict` usually don't, but a verdict can still be answered with new instructions.
- After a reconnect, the CLI sends the pending `expects_reply` message again with the same `id`. The app must treat a repeated `id` from the same session as the same message, not a new one.
- A new `expects_reply` message replaces any earlier unanswered one from the same session.

**`status`**: what the agent is doing. The app shows it next to the session.

```json
{"type":"status","state":"working","note":"Bash: npm test"}
```

**`resolved`**: a message no longer needs an answer, for example because the human typed one in the terminal. The app marks it answered and dismisses its notice.

```json
{"type":"resolved","id":"m-1","by":"terminal"}
```

**`bye`**: the session is ending. The app marks the session disconnected. It keeps the messages until the user clears them.

```json
{"type":"bye"}
```

### App → CLI

**`welcome`**: the answer to `hello`.

```json
{"type":"welcome","v":1,"app":"Dan/0.1.0"}
```

**`reply`**: the human's answer.

```json
{"type":"reply","id":"r-7","in_reply_to":"m-1","text":"Use SQLite.","source":"voice"}
```

`in_reply_to` is optional. The CLI takes any reply that arrives while the agent is waiting as the answer. A reply that arrives while the agent works is passed on with the next prompt.

### Either direction

**`ping`** / **`pong`**: liveness checks. Answer every `ping` with a `pong`.

## A typical session

```
dan  → app   hello
app  → dan   welcome
dan  → app   status   working "Read: src/server.ts"
dan  → app   status   working "Bash: npm test"
dan  → app   message  m-1 question expects_reply
dan  → app   status   waiting
app  → dan   reply    in_reply_to m-1 "Per API key." (voice)
dan  → app   status   working
dan  → app   message  m-2 verdict
dan  → app   status   waiting
             … the human says "stop" …
app  → dan   reply    in_reply_to m-2 "stop"
dan  → app   message  m-3 verdict "Okay, ending the session."
dan  → app   bye
```

## Versioning

`v` changes only for incompatible changes. New optional fields and new `type` or `kind` values can be added within version 1, which is why both sides ignore what they don't recognize. When the app sees an unknown `kind`, it shows the message as an `update`.

## Writing your own client

Any program can talk to Dan.app. This shell example uses `nc -U`, available on macOS:

```bash
{
  printf '%s\n' '{"type":"hello","v":1,"session":{"id":"demo","name":"demo"},"client":"nc"}'
  printf '%s\n' '{"type":"message","id":"m-1","kind":"question","text":"Ship it?","expects_reply":true}'
  sleep 60
} | nc -U ~/.dan/dan.sock
```

The `reply` line is printed when you answer. For scripts, `dan ask` and `dan say` already do this for you.
