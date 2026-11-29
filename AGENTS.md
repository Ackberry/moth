# Working on Moth

Conventions below come from recent merged work in [GoogleCloudPlatform/khi](https://github.com/GoogleCloudPlatform/khi), [google/go-github](https://github.com/google/go-github), [tektoncd/pipeline](https://github.com/tektoncd/pipeline), [Ackberry/taal](https://github.com/Ackberry/taal) (including that repo's `AGENTS.md`), and [Ackberry/haraesume](https://github.com/Ackberry/haraesume). Follow them for new Moth changes. Do not invent style that is not already in those PRs or in this repository.

## Safety

- Moth supports assisted filling for TECO and provides copy-paste packets for Tampa Connect, county, and FDOT. When assisting with a form, fill the available report details and advance through any intermediate steps. If a CAPTCHA appears, pause for the human to complete it in the same browser session, then resume filling. Stop before final submission so the human can review and edit the form and press Submit themselves. Keep the copy-paste packet available if assistance cannot finish. None of the agencies accept reports by email.
- Keep secrets in environment variables (see `.env.example`). Do not commit `.env`, provider API keys, webhook secrets, or `MOTH_TICK_SECRET`. On a Sprite, the gateway adds provider keys; do not put those keys in `moth.env`.
- Do not put credentials, inbox contents, or a real reporter's personal data in issues, commit messages, or PR bodies.

## Layout

Go 1.22. One module, `github.com/Ackberry/moth`. Packages stay small and named for the job they do:

| Path | Role |
| --- | --- |
| `cmd/moth` | CLI: `serve` (default), `seed`, `demo-mail -case ID` |
| `internal/engine` | Case lifecycle: ingest, tick, re-photo |
| `internal/routing` | ArcGIS lookup and agency decision |
| `internal/packet` | Copy-paste form packet |
| `internal/store` | On-disk cases and photos under `DATA_DIR` |
| `internal/web` | HTTP UI, `/tick`, AgentMail webhook |
| `internal/mail` | AgentMail client, classification, Svix checks |
| `internal/ai` | Jev / Ollama clients and mocks |
| `internal/cases`, `internal/config`, `internal/draft`, `internal/exif` | Models, env, draft text, photo metadata |
| `scripts/sprite-run.sh` | Sprite service entrypoint |
| `.github/workflows/tick.yml` | Manual POST to `/tick` |

`cmd/moth` wires dependencies and exits. Business rules live in `internal/*`. HTTP handlers stay focused on input and output.

## Build, test, and run

```bash
go test ./...
gofmt -l .
go vet ./...
go build -o moth ./cmd/moth
go run ./cmd/moth                 # http://127.0.0.1:8080
MOTH_DEMO=true DATA_DIR=./demo-data go run ./cmd/moth seed
MOTH_DEMO=true DATA_DIR=./demo-data go run ./cmd/moth serve  # sample cases need the opt-in on serve too
MOTH_DEMO=true DATA_DIR=./demo-data go run ./cmd/moth demo-mail -case demo-fowler
```

No database and no API keys are required for the default mock path. With `JEV_BASE_URL` and `OLLAMA_BASE_URL` empty, `MOTH_MOCK` stays true.

Run the checks that apply before pushing, and say what ran. If a check could not be run, say why (for example, missing credentials or a live browser flow that was not exercised). See [khi#1229](https://github.com/GoogleCloudPlatform/khi/pull/1229), [khi#1186](https://github.com/GoogleCloudPlatform/khi/pull/1186), [taal#39](https://github.com/Ackberry/taal/pull/39), and [haraesume#46](https://github.com/Ackberry/haraesume/pull/46).

## Commits

Use conventional commits with a short scope and an imperative summary:

```text
<type>(<scope>): <imperative summary>
```

Types: `feat`, `fix`, `docs`, `refactor`, `test`, `ci`, `chore`. Scopes should name the area changed (`routing`, `engine`, `mail`, `web`, `ai`, `repo`). Examples from merged work:

- `refactor(mcp): reuse shared normalization for render_timelines maxNodes` ([khi#1229](https://github.com/GoogleCloudPlatform/khi/pull/1229))
- `feat(events): add event photos and private reference images` ([taal#39](https://github.com/Ackberry/taal/pull/39))
- `docs: document StepAction support in Hub Resolver` ([tektoncd/pipeline#10275](https://github.com/tektoncd/pipeline/pull/10275))

Keep each commit one logical change a reviewer can understand on its own. Split larger work into steps, and include the tests and comments that belong to that step. Add a body when the reason or tradeoff needs explaining. These habits are written down in [taal's `AGENTS.md`](https://github.com/Ackberry/taal/blob/main/AGENTS.md) and show up in the khi and taal histories (for example the focused commits inside [khi#1162](https://github.com/GoogleCloudPlatform/khi/pull/1162) and [khi#829](https://github.com/GoogleCloudPlatform/khi/pull/829)).

This repository's first two commits were written by a Cursor agent and do not follow this format. New commits should.

## Pull requests

Title PRs the same way as commits. Follow KHI's concise style, as [taal's `AGENTS.md`](https://github.com/Ackberry/taal/blob/main/AGENTS.md) already requires.

Write a short summary of what changed and why. Include a brief **Testing** (or **Verification**) note that lists the commands run and anything still unverified. Link the issue with `Closes #N` or `Fixes #N` when the PR resolves it. Keep the commit-by-commit breakdown in GitHub's Commits tab rather than repeating it in the body. Examples: [khi#1229](https://github.com/GoogleCloudPlatform/khi/pull/1229), [khi#1162](https://github.com/GoogleCloudPlatform/khi/pull/1162), [taal#29](https://github.com/Ackberry/taal/pull/29), [haraesume#46](https://github.com/Ackberry/haraesume/pull/46).

Keep a pull request focused. When review of [khi#1186](https://github.com/GoogleCloudPlatform/khi/pull/1186) turned up related `maxNodes` default-and-cap logic, that work went into a follow-up issue and [khi#1229](https://github.com/GoogleCloudPlatform/khi/pull/1229) instead of expanding the original PR.

## Go style

- Reuse a shared helper rather than copying defaulting, capping, or formatting logic. [khi#1186](https://github.com/GoogleCloudPlatform/khi/pull/1186) and [khi#1229](https://github.com/GoogleCloudPlatform/khi/pull/1229) exist for that reason.
- Exported functions, types, and important unexported helpers get a doc comment. Comments explain why a choice was made, not what the next line does. See the pagination placement comments in [khi#1186](https://github.com/GoogleCloudPlatform/khi/pull/1186), the protojson line-number comment in [khi#1162](https://github.com/GoogleCloudPlatform/khi/pull/1162), and `TECOWhere` / "A City-style tag is never sent to the TECO layer" in `internal/routing`.
- Return errors to the caller. `log.Fatal` stays in `main`. Add enough context for the caller to act; do not swallow an error that changes the decision.
- Match the surrounding package: interfaces for swap-in clients (`ai.Decider`, `mail.Mailer`), table-driven tests for input matrices, and recorded fixtures when the code talks to the network.
- Prefer `gofmt` idioms (grouped parameters of the same type, and so on) when a reviewer points them out, as in [khi#1186](https://github.com/GoogleCloudPlatform/khi/pull/1186).

## Tests

- Cover the behavior you changed. For a matrix of inputs, write a table-driven test, as in [khi#1229](https://github.com/GoogleCloudPlatform/khi/pull/1229) (`NormalizePageSize` / `maxNodes`: negative, zero, in-range, exact cap, above cap) and [khi#1162](https://github.com/GoogleCloudPlatform/khi/pull/1162) (`TestHasKLogHeader`, `TestReconstructKLogLine`).
- Routing tests replay recorded ArcGIS responses under `internal/routing/testdata`. They must not call the network. Add a fixture when you need a new live-layer case; do not hit Tampa, Hillsborough, or FDOT from unit tests.
- Engine tests use an on-disk store in `t.TempDir()`, a mocked decider/mailer, and a fixed clock.
- If a test only covers the shared marshal path, say so, and offer a focused case if a reviewer wants one ([go-github#4379](https://github.com/google/go-github/pull/4379)).

## Review responses

Answer review comments with what changed and why, then push the fix. Examples:

- [khi#1162](https://github.com/GoogleCloudPlatform/khi/pull/1162#discussion_r4355325969): adopted the pass-through for messages that already have a klog header, explained the allocation-free check, and listed the new test cases.
- [khi#1186](https://github.com/GoogleCloudPlatform/khi/pull/1186#discussion_r4385842085): explained which path already called the shared helper, asked whether the reviewer wanted it repeated, and offered a follow-up for related logic.
- [go-github#4379](https://github.com/google/go-github/pull/4379): split request structs when asked, described each follow-up commit, and added tests for the cases reviewers flagged (including large IDs).

If a comment was missed, say so and fix it. Do not argue past a clear request; implement it or ask one concrete question.
