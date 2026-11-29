# Moth

Moth follows a reported Tampa streetlight outage until the lamp is actually on.

A person uploads a photo and a location. Moth looks up who owns the pole, writes a packet for the right form, and stores the case. For TECO, Moth can also fill the form in a local browser. The reporter reviews and submits the report on the agency site. Replies land in an AgentMail inbox. A cron hit every 15 minutes reads that inbox, files confirmations and closures, and drafts a nudge when a case goes stale. When an agency says the work is closed, the case page asks for a new photo and a vision model says `fixed` or `not_fixed`.

## Run locally

Go 1.22 or newer. No database and no API keys are required.

```bash
cp .env.example .env
go run ./cmd/moth owner invite
go run ./cmd/moth
```

Open http://127.0.0.1:8080 and enter the invitation code printed by the CLI. With `JEV_BASE_URL` and `OLLAMA_BASE_URL` empty, `MOTH_MOCK` stays true: pole-tag reading, the fixed/not-fixed call, and email drafts run in-process. Routing still calls the public ArcGIS layers.

```bash
go test ./...
go build -o moth ./cmd/moth
```

Cases, photos, owner credentials, and share records live under `DATA_DIR` (default `./data`). That directory is the persistent disk when you run this on a Sprite.

### Edit the invite page

The Go template lives in `internal/web/templates/owner.html`. The Glyph Swell component lives in `components/ui`, the shared location for reusable shadcn-style components. `components.json` maps the shadcn CLI to that folder and to the Tailwind entry point, `styles/invite.css`. TypeScript resolves the same `@/components/ui` alias through `tsconfig.json`.

With Node.js 20 or newer, install the locked React, Tailwind, and TypeScript dependencies and regenerate the assets after editing the template, component, or stylesheet:

```bash
npm ci
npm run typecheck
npm run build
```

Commit the regenerated `internal/web/static/invite.css` and `internal/web/static/invite.js`. Go embeds these files so the server builds and runs without Node.js. To install another shadcn component, run `npx shadcn@latest add <component>` from the repository root. See the [shadcn manual setup](https://ui.shadcn.com/docs/installation/manual) and [Tailwind CLI setup](https://tailwindcss.com/docs/installation/tailwind-cli).

## Case access

Moth has one owner. The owner can open reports, see existing cases, and update them. Run `moth owner invite` with the same `DATA_DIR` as the server. The code works once within seven days, and signing in starts a 30-day browser session. Run `moth owner revoke-all` to invalidate all outstanding owner invitations and sessions.

To give a reviewer access, open a case and choose **Share**. Preview the selected fields, create a link, and copy it when Moth displays it. Anyone with the link can view the case and its shared photos for up to 14 days. The owner can revoke the link from the same case. Reviewer access survives owner sign-out and is controlled through the case’s share settings.

A shared case shows the routing decision, status timeline, and before-and-after photos. Reporter email and saved agency email excerpts are separate opt-ins. Review the photos for visible personal details. Moth strips embedded metadata from shared copies. The page reflects later updates to the case. Successful page views are recorded as UTC timestamps in the corresponding `DATA_DIR/shares/*.views` file.

### Try the three sample points

The new-report form has buttons for these. They are real inventory points recorded on 28 Nov 2026:

| Place | Coordinates | What Moth should decide |
| --- | --- | --- |
| Fowler Ave and 51st | 28.054591, -82.398268 | TECO legacy grid `2714845261` |
| City pole FW56 | 28.054706, -82.409000 | Tampa Connect. The tag `FW56` is never sent to TECO |
| E Fletcher Ave | 28.06911, -82.40776 | County road (`authrty` H), even though the point is inside the city limits |

### Demo cases and a fake closed email

```bash
export MOTH_DEMO=true DATA_DIR=./demo-data
go run ./cmd/moth seed
go run ./cmd/moth owner invite
go run ./cmd/moth serve
go run ./cmd/moth demo-mail -case demo-fowler
```

`seed`, `demo-mail`, and `serve` on this directory all need `MOTH_DEMO=true`. Exporting both variables keeps every command on the same demo `DATA_DIR`; without the opt-in, `serve` refuses to start because the directory holds demo cases. `seed` writes three cases labeled **Demo data**. Keep this directory separate from live cases. The seed command can create a demo case with the same pole number as an existing report. An agency reply that mentions only the pole could match the seeded case.

`demo-fowler` is already several days old, so an authenticated `POST /tick` will draft a follow-up for it. While `MOTH_DEMO=true`, a signed-in owner can choose **Simulate a closed email**. The action updates the local case and drafts any follow-up locally.

The submission demo is a [simulated walkthrough](DEMO.md). A public interactive demo is tracked in [#13](https://github.com/Ackberry/moth/issues/13).

Use the [real-report pilot checklist](PILOT.md) when filing and tracking a genuine outage.

## How a case moves

1. **Packet ready.** Photo, coordinates, agency, and the copy-paste packet are stored.
2. **Submitted.** You file the form yourself and, if the site gives you one, save the request number on the case.
3. **Confirmed / in progress.** Inbox mail that matches the request number, the case id, or the pole id.
4. **Awaiting re-photo.** A closure email. Upload a new picture of the same pole.
5. **Fixed** or **not fixed.** The not-fixed result saves a reopen draft on the case.

Moth saves nudges, re-photo requests, and reopen notes on the case. Nudges and reopen notes use the agency reply address when available. Re-photo requests use the reporter address if one was provided. A human reviews and sends any follow-up, including when AgentMail is configured. If Ollama fails or returns a blank draft, Moth saves the built-in template and shows a notice beside it.

Mail is classified with phrases first (`closed`, `scheduled`, `request number`, and similar). Anything left over is a Jev choice question when Jev is configured.

## Assisted TECO filing

In a ready TECO case, choose **Download TECO filing packet**. Run the helper from a terminal on your computer with Chrome or Chromium installed. This also works when the Moth server is hosted on a Sprite. Use the path to the file your browser downloaded.

```bash
go build -o moth ./cmd/moth
./moth assist-teco "$HOME/Downloads/moth-teco-CASEID.json"
```

Moth opens the TECO form in a separate window. Enter any details the terminal asks for in that window. If a CAPTCHA appears, complete it in the same tab and return to the terminal to confirm. Review and edit the form, press **Send** in the browser when ready, and then close the form tab. Return to the Moth case and use **I submitted this** to record the filing.

The downloaded JSON contains the filing details, so keep it private. If the helper stops partway through, you can finish in the open tab using the copy-paste packet on the case page.

Tampa Connect, Hillsborough County, and FDOT use the copy-paste packet. The Tampa Connect adapter still needs to map the City service workflow, including any account step. The county adapter needs a verified report entry point and required fields. The FDOT adapter needs a verified District 7 filing path and required fields. Each adapter will need a fixture that exercises the reporter handoff.

Run the browser tests against local fixtures with `MOTH_TEST_BROWSER=headless go test ./internal/forms`. Use `MOTH_TEST_BROWSER=headed` to run them in visible windows.

## Routing

Search radius defaults to 40 meters (`INVENTORY_RADIUS_M`, `ROAD_RADIUS_M`).

1. A 6 or 10 digit tag is a TECO `Legacy_Grid_Number`. Anything with a letter, such as `FW56`, is a City `POLEID` and is not put in a TECO `where` clause.
2. Otherwise the nearest pole in either inventory wins.
3. If the matched City inventory record names Tampa Electric in `MAINTAINEDBY`, route the report to TECO. A valid 6- or 10-digit `LEGACYGRID` supplies the TECO pole number. If the grid is missing or invalid, the packet answers `No` to the pole-identification question, leaves the pole-number field empty, and provides the available location or pinned coordinates.
4. If neither inventory hits, the Hillsborough roadway layer field `authrty` decides: `H` county, `S` FDOT, `C` city, `X` private. A private driveway that meets a public road at the same point loses to the public road. City limits and FDOT RCI are checked as well and recorded on the case. They do not override a county road inside the city.

Layers:

- TECO, TrafficManagementViewer layer 21: `https://arcgis.tampagov.net/arcgis/rest/services/Transportation/TrafficManagementViewer/MapServer/21` (`Legacy_Grid_Number`)
- City: `https://arcgis.tampagov.net/arcgis/rest/services/Transportation/StreetLightsCOT/FeatureServer/0` (`POLEID`, `MAINTAINEDBY`, `LEGACYGRID`)
- Roads: `https://gisdextweb1.hillsboroughcounty.org/arcgis/rest/services/Hosted/Roads_and_Transportation/FeatureServer/1/query` (`authrty`)
- City limits: `https://arcgis.tampagov.net/arcgis/rest/services/AdministrativeArea/TampaBoundary/FeatureServer/0/query`
- FDOT RCI layer 15: `https://gis.fdot.gov/arcgis/rest/services/RCI_Layers/FeatureServer/15/query` (sent with a browser User-Agent; the server answers 403 without one)

Unit tests replay recorded responses for the three points above. They do not call the network. See `internal/routing/testdata`.

## Sprite

The filesystem on a Sprite is a normal ext4 disk and it survives pause and cold boot. Put `DATA_DIR` somewhere on that disk (`$HOME/moth-data` is fine). A process you started by hand does not survive a cold boot, so run Moth as a service. The Sprite URL routes to the service port.

### Deploy the private mock baseline

Use the dedicated `moth-mock` Sprite for this walkthrough. Install the CLI and sign in to the intended Fly.io organization. List its Sprites and run `sprite create` once if `moth-mock` is absent. Confirm `sprite info` reports `Auth: sprite` before installing the service. [Sprites quickstart](https://docs.fly.io/sprites/quickstart)

```bash
curl -fsSL https://sprites.dev/install.sh | sh
sprite login
sprite list
sprite create --skip-console moth-mock
sprite info -s moth-mock
```

Build a Linux binary and copy it over. The binary is static (pure Go).

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o moth ./cmd/moth
sprite file push -s moth-mock ./moth /home/sprite/moth
sprite file push -s moth-mock ./scripts/sprite-run.sh /home/sprite/sprite-run.sh
sprite exec -s moth-mock -- chmod +x /home/sprite/moth /home/sprite/sprite-run.sh
```

On `moth-mock`, create `/home/sprite/moth.env` with file mode `600`. Use the dedicated demo data directory and the HTTPS URL printed by `sprite info`. Leave provider connection settings and `MOTH_TICK_SECRET` unset for this baseline. The tick endpoint stays disabled and the webhook requires a signing secret before it can accept callbacks.

```bash
PORT=8080
DATA_DIR=/home/sprite/moth-demo-data
MOTH_PUBLIC_URL='https://<moth-mock-host>'
MOTH_MOCK=true
MOTH_DEMO=true
AGENTMAIL_VERIFY=true
```

Register the HTTP service. `sprite-run.sh` loads `moth.env` before starting the binary. The Sprite runtime uses the service definition to start Moth after a cold boot. [Sprite services](https://docs.fly.io/sprites/concepts/services)

```bash
sprite exec -s moth-mock -- sprite-env services create moth \
  --cmd /home/sprite/sprite-run.sh \
  --http-port 8080
```

Open the URL from `sprite info -s moth-mock` and sign in to Fly.io. Check the external `/healthz` URL without Fly credentials and confirm that Fly requires authentication. [Sprite URL authentication](https://docs.fly.io/sprites/concepts/networking)

Provision the Moth owner login from a trusted terminal and enter the printed code in the Moth sign-in page.

```bash
sprite exec -s moth-mock -- sh -ec 'set -a; . /home/sprite/moth.env; /home/sprite/moth owner invite'
```

### Verify persistence and roll back a release

With the service configured to use `/home/sprite/moth-demo-data`, seed demo data and check the health endpoint inside the Sprite.

```bash
sprite exec -s moth-mock -- sh -ec '
  set -a
  . /home/sprite/moth.env
  test "$DATA_DIR" = /home/sprite/moth-demo-data
  /home/sprite/moth seed
'
sprite exec -s moth-mock -- curl -fsS http://127.0.0.1:8080/healthz
```

In the signed-in Moth browser, open `/cases/demo-fowler`, confirm the **Demo data** label, and save the original photo from `/cases/demo-fowler/photos/before`. Record its SHA-256 checksum, then restart the service.

```bash
sprite exec -s moth-mock -- sprite-env services restart moth
```

Repeat the health check, open the case again in the signed-in browser, and compare the saved photo checksum without reseeding. To verify a fresh VM boot, record `/proc/sys/kernel/random/boot_id` inside the Sprite, then restart the Sprite from the Fly.io dashboard or run the command below. Confirm the boot ID changed, Moth started automatically, and the checks still pass with the same photo checksum. The `cold` status can also include suspended VMs that resume existing processes. [Fly.io lifecycle clarification](https://community.fly.io/t/when-is-a-sprite-actually-cold-reported-cold-sprite-woke-with-its-original-process-running/28288/4)

```bash
sprite api -s moth-mock /v1/sprites/moth-mock/restart -- -fsS -X POST
```

On 2026-11-29, the Linux amd64 build from `e368369` ran on `moth-mock` with `MOTH_MOCK=true` and `DATA_DIR=/home/sprite/moth-demo-data`. The anonymous external `/healthz` request returned `302` to Fly sign-in. The local `/healthz` returned `ok` before the restart, after the service restart, and after the VM restart. The VM boot ID changed from `904b50d6-aad1-49f6-be69-537100150403` to `79329b71-8e88-42ae-b9be-ca2ff4e5cb6a`, and Moth started automatically. At each stage, an authenticated HTTP request opened `demo-fowler` and downloaded its original photo. The case JSON and photo checksums matched across all three checks without reseeding. The photo SHA-256 was `929f5b258746200163719f43ce9474f3e2f64d78510ab5303d985ba711019274`.

To roll back a first deployment with no previous release, run `sprite exec -s moth-mock -- sprite-env services delete moth`. This removes the HTTP service definition and preserves the demo data. To redeploy, register the service again.

Before an update, back up the working release files. To roll back, stage them next to the active files and rename them into place, then restart Moth and repeat the HTTP checks with the same `DATA_DIR`.

```bash
# Before updating
sprite exec -s moth-mock -- sh -ec '
  cd /home/sprite
  cp -p moth moth.previous
  cp -p sprite-run.sh sprite-run.sh.previous
'

# To roll back
sprite exec -s moth-mock -- sh -ec '
  cd /home/sprite
  cp -p moth.previous moth.rollback
  cp -p sprite-run.sh.previous sprite-run.sh.rollback
  mv moth.rollback moth
  mv sprite-run.sh.rollback sprite-run.sh
  sprite-env services restart moth
'
```

### Configure live providers

Use the `moth` Sprite for the live deployment. When enabling the connectors, update its `/home/sprite/moth.env` using `.env.example`. Use a live `DATA_DIR` separate from seeded demo data. For an initial rollout, choose a fresh directory if the example path already contains seeded cases. Keep the demo directory for private testing.

```bash
PORT=8080
DATA_DIR=/home/sprite/moth-data
MOTH_INBOX_EMAIL=you@your-agentmail-domain
MOTH_PUBLIC_URL='https://<the-url-from-sprite-info>'
MOTH_MOCK=false
MOTH_DEMO=false
MOTH_TICK_SECRET='<long random string>'
AGENTMAIL_BASE_URL='https://api.sprites.dev/v1/gateway/agentmail/<connection_id>'
AGENTMAIL_INBOX_ID='<inbox id>'
AGENTMAIL_WEBHOOK_SECRET=whsec_...
AGENTMAIL_VERIFY=true
JEV_BASE_URL='https://api.sprites.dev/v1/gateway/typesafe/<connection_id>'
JEV_MODEL=jev-latest
OLLAMA_BASE_URL='https://api.sprites.dev/v1/gateway/ollama/<connection_id>'
OLLAMA_MODEL='<a model on your Ollama Cloud account>'
```

The gateway adds provider API keys. Restart the service to load the updated configuration. On a new data directory, run the owner invitation command again because each directory has its own owner credentials. Use a controlled test case with its own Moth case ID to verify owner sign-in and sharing before opening the URL for AgentMail and GitHub Actions.

```bash
sprite config update -s moth --url-auth public
sprite info -s moth
```

#### Production data checks

- `MOTH_DEMO` is off unless set to `true`. With it off, `moth serve` refuses to start when any case in `DATA_DIR` is flagged demo, and `moth seed` and `moth demo-mail` refuse to run. Point `DATA_DIR` at a clean directory instead of clearing an old one in place.
- Remove synthetic fixtures, such as the `moth-tick5-*` case directories, from the deployed `DATA_DIR`, or move them to a separate directory. Tests and scripts create fixtures only in temporary directories.

In a signed-out browser, check that the homepage goes to Moth sign-in, the private case and photo URLs return 404, and the synthetic shared case and its shared photos open. Verify a signed webhook and authenticated tick on the deployed service. Keep share URLs out of any upstream request-path logs. [Sprite networking](https://docs.fly.io/sprites/concepts/networking) · [Services](https://docs.fly.io/sprites/concepts/services)

### Connectors

In the Fly dashboard: organization, Sprites, Connectors. Add AgentMail, TypeSafe (Jev), and Ollama. A new connector refuses every Sprite until you grant access by name, label, or the whole org.

Gateway shape: `https://api.sprites.dev/v1/gateway/<provider>/<connection_id>/...`

- AgentMail: `GET /v0/inboxes/{id}/threads` and `GET /v0/inboxes/{id}/threads/{thread_id}`. Moth does not call message URLs, because message ids that contain `=` are rejected. It also does not create webhooks through the gateway (that path is blocked) and it does not request attachments (blocked).
- Jev: `POST /v1/systemone` with `TypeSafe-Danger-Zone-Images: true` for photos. Pole tags are read as a row of choice questions (System One returns a choice, not free text). Fixed / not fixed is one choice question over the before and after images.
- Ollama: `POST /api/chat` with `"stream": false`. The gateway buffers the native stream.

For a private model smoke test, set `MOTH_MOCK=false` and configure only the Jev and Ollama variables. `MOTH_DEMO=true` keeps simulated closure available. Moth shows the mock verdict selector only in mock mode.

A re-photo error or an unexpected Jev verdict leaves the case at its current status so the reporter can retry. A valid `fixed` or `not_fixed` verdict updates the case and records the confidence, with no minimum confidence threshold. An unreadable pole tag lets routing proceed using location.

### AgentMail setup and verification

Use a controlled inbox and a separate `DATA_DIR` for synthetic cases on `moth`. Verify that scheduled ticks cannot reach the service during this run so you can attribute case updates to webhooks or manual ticks.

Build from a clean checkout of the release commit. For an existing service, back up the binary, launcher, and environment on the Sprite before replacing them. Keep the environment backup private. Use the build and copy commands from the [Sprite deployment steps](#deploy-the-private-mock-baseline) with `moth` as the target. Stage the binary and launcher alongside the active files before renaming them into place, then restart the service. Check the running service's health and compare the deployed binary’s `vcs.revision` with the release commit. Confirm `vcs.modified=false`.

```bash
sprite exec -s moth -- go version -m /home/sprite/moth
sprite exec -s moth -- curl -fsS http://127.0.0.1:8080/healthz
```

On the test data directory, issue a Moth owner invitation from a trusted terminal.

```bash
sprite exec -s moth -- sh -ec 'set -a; . /home/sprite/moth.env; /home/sprite/moth owner invite'
```

With Fly authentication still enabled, verify in an owner session that a synthetic case and its original photo both open. Sign out of Moth and check that the same case and photo routes return `404`.

1. Open **Sprites → Connectors** in the Fly dashboard and add AgentMail using a key scoped to the controlled inbox with the `message_read` permission. Grant access to the `moth` Sprite and verify the authorized Sprite list. A name prefix of `moth` also matches `moth-mock`. Use a label specific to `moth` if needed. Copy the exact gateway base URL from the connector detail page into `AGENTMAIL_BASE_URL`. The [gateway list](https://docs.fly.io/sprites/concepts/connectors) from inside the Sprite should show AgentMail under `connections` after the grant.
2. Set `AGENTMAIL_INBOX_ID` to the controlled inbox ID and `MOTH_INBOX_EMAIL` to its address. From inside the Sprite, confirm that `GET /v0/inboxes/{id}/threads?limit=1` returns `200`. Discard the response body and record the status code.
3. In AgentMail, create an [inbox-scoped webhook](https://docs.agentmail.to/api-reference/inboxes/webhooks/create) for `message.received` at `https://<sprite-host>/webhook/agentmail`. Set `AGENTMAIL_WEBHOOK_SECRET` to the webhook’s signing secret and `AGENTMAIL_VERIFY=true` in the Sprite’s `/home/sprite/moth.env` (mode `600`). Keep the AgentMail API key in the connector.
4. Restart the `moth` service and verify `/healthz`. Set the Fly URL to public as described under [Configure live providers](#configure-live-providers). From outside the Sprite without Fly credentials or Moth cookies, confirm that the existing synthetic case and photo still return `404`. An unsigned POST to `/webhook/agentmail` should return Moth’s `401` response with `signature rejected`. A Fly sign-in response means the request stopped at the proxy. Moth returns `503` when signature verification or its secret is missing. Signed events must carry the configured `AGENTMAIL_INBOX_ID` to update cases.

On 2026-11-29, the clean Linux amd64 build from `831ceae878766cdfacd169c1817b2e9dc42c00c2` was deployed to `moth` and returned `200` at the local health endpoint. The AgentMail connector appeared in the Sprite gateway list and the thread-list request returned `200`. On the isolated synthetic dataset, Moth returned `200` for the case and original photo in an owner session. After the Fly URL was made public, anonymous requests to the same routes returned `404`. An unsigned callback through Fly returned Moth's `401 signature rejected`.

#### Verify signed delivery

From a controlled sender, send these messages one at a time. Start with a fresh submitted synthetic case with a blank request number and no email events. Use a request number unique to this run. After each send, check for a `POST 204` in Moth's service log and verify the case state and counts before sending the next message. Keep other POST requests, including manual ticks, out of this window so the status can be attributed to the callback.

| Subject or body | Expected result |
| --- | --- |
| We have received your report for case `<case-id>`. Request number TEST-10001. | The case is **Confirmed** and records `TEST-10001`. |
| Status update for TEST-10001. A technician has been assigned. | The case is **In progress**. |
| Request TEST-10001 is now closed. The repair is complete. | The case is **Awaiting re-photo** with an unsent re-photo draft. |
| Status update for TEST-99999. A technician has been assigned. | The webhook returns `204` and cases stay unchanged. |

After closure, the case should have three email events and one unsent re-photo draft. Repeat the unsigned POST and check for `401` and unchanged cases. If AgentMail offers delivery replay, replay the same closure event and check for another `204` with the same event and draft counts. Otherwise, send a signed test callback through Fly using the message ID already recorded for the synthetic closure. A new email with the same subject has a new message ID. Record how the replay was sent. [AgentMail delivery and retries](https://docs.agentmail.to/webhooks-overview)

For the webhook and poll overlap check, run a manual tick after the three signed deliveries and before pausing the webhook. Expect HTTP `200`, `poll_status: completed`, a positive `polled` count, and `ingested: 0`. The case should still have three email events and one unsent re-photo draft.

On 2026-11-29, live AgentMail confirmation, progress, and closure callbacks reached Moth through Fly and returned `204`. The case moved through **Confirmed**, **In progress**, and **Awaiting re-photo** and ended with three email events and one unsent re-photo draft. A signed unmatched delivery returned `204` and an unsigned request returned `401`. Cases stayed unchanged. Two locally signed replays of the recorded closure message ID through Fly also returned `204` and left the cases unchanged. The overlap tick returned `200` with `poll_status: completed`, `polled: 6`, and `ingested: 0`. The Linux amd64 webhook and owner-route fixtures from `831ceae` also passed on the Sprite.

#### Verify manual polling and recovery

Run manual ticks on the Sprite with this command. It reads the secret from `moth.env` and passes the authorization header to curl over stdin.

```bash
sprite exec -s moth -- sh -ec '
  . /home/sprite/moth.env
  printf "Authorization: Bearer %s\n" "${MOTH_TICK_SECRET:?}" |
    curl --silent --show-error --fail-with-body --max-time 90 \
      --write-out "\nHTTP %{http_code}\n" \
      --request POST --header @- http://127.0.0.1:8080/tick
'
```

1. Disable the test webhook in AgentMail. Run a successful manual tick to establish a cursor, then read `last_poll` from `$DATA_DIR/tick.json` on the Sprite. Use the same data directory for the rest of the check.
2. Use a fresh submitted synthetic case with no request number. Send a progress message with a fresh request number, then a confirmation with that number and the case ID. Verify that both messages reached the inbox in that order before running another tick.
3. Back up `moth.env` privately. Temporarily point `AGENTMAIL_BASE_URL` at an unavailable connection on the same gateway and restart Moth. Leave `AGENTMAIL_INBOX_ID` set so the tick attempts the poll. Run one manual tick. Expect HTTP `500`, `poll_status: failed`, no new email events, and the same `last_poll` value.
4. Restore the original environment and restart Moth. Run one manual tick. Expect HTTP `200`, `poll_status: completed`, and `ingested: 2`. The cursor should advance and the case should be **In progress** with two email events. A repeat tick should report `ingested: 0` with the same event count. Restore the original environment if the failure check stops early, and re-enable the test webhook when finished.

Keep the deployed revision, status codes, poll outcomes, whether the cursor changed, and case states and counts in verification notes. Check counts without copying inbox contents, reporter details, or secrets.

On 2026-11-29, the Linux amd64 poll recovery fixtures from `831ceae` passed on the `moth` Sprite. With the test webhook disabled in AgentMail, the same revision polled the live inbox. With the gateway connection made temporarily unavailable, the manual tick returned `500` with `poll_status: failed`. The cursor stayed unchanged and the synthetic case stayed **Submitted** with zero email events and zero drafts. After restoring the gateway configuration, the tick returned `200`, applied both pending messages, and advanced the cursor. The case reached **In progress** with two email events and zero drafts. A repeat tick returned `200` and ingested zero. No callbacks succeeded during the polling check. After the webhook was re-enabled in AgentMail, a new signed unmatched delivery returned `204` and left the cases unchanged.

To roll back the AgentMail rollout, disable the test webhook in AgentMail and restore the previous Fly URL authentication setting. Restore the previous environment and, if rolling back the release, the previous binary and launcher. Restart Moth and verify its health. Revoke the test connector grant if it is no longer needed. Keep the test `DATA_DIR` and its `tick.json` cursor for a later retry with the same inbox.

### GitHub Actions cron

`.github/workflows/tick.yml` POSTs `/tick` every 15 minutes at `:07`, `:22`, `:37`, and `:52` UTC to avoid the top-of-hour scheduling peak. Complete [AgentMail setup and verification](#agentmail-setup-and-verification) with the controlled inbox first. Deploy the binary that reports `poll_status` to the live `moth` Sprite and confirm its revision. Keep the workflow disabled during setup so a scheduled run cannot change the fixture cases.

1. Set a long random `MOTH_TICK_SECRET` in `/home/sprite/moth.env` (mode `600`) and restart the Moth service. In GitHub, open **Settings → Secrets and variables → Actions**. Add the exact live HTTPS URL from `sprite info -s moth` as the repository secret `MOTH_BASE_URL`, and add the matching bearer secret as `MOTH_TICK_SECRET`.
2. From outside the Sprite and without Fly credentials, send an unauthenticated `POST /tick` to that HTTPS URL. Expect Moth's `401` with body `unauthorized`. A Fly sign-in response means the request stopped at the proxy. Follow [the live URL setup](#configure-live-providers) and recheck the owner-protected routes. Moth returns `503` if its tick secret is unset.
3. Prepare a synthetic case marked as submitted with no nudge and quiet for at least `STALE_AFTER` (default 72h). Pause the test webhook and send a fresh progress message to the controlled inbox for a separate synthetic case. Enable **Actions → Tick**, use **Run workflow**, and open the `workflow_dispatch` run. Check for HTTP `200`, `Poll: completed`, and counts consistent with the fixtures. Confirm in Moth that the message produced one case update and the stale case gained one unsent nudge draft. If a scheduled run picked up the fixtures first, record which run handled them. Re-enable the test webhook when finished.
4. Repeat the tick within `NUDGE_EVERY` (default 24h) and confirm the stale case still has exactly one unsent nudge. If `STALE_AFTER` is longer than `NUDGE_EVERY`, this live check covers repeated ticks under that configuration. The fixed-clock engine test also exercises the minimum gap when a case becomes stale again before the interval elapses.
5. With the workflow on the default branch, close the app sessions and end any active `sprite exec` or console sessions. Avoid sending more test mail during this check so a callback cannot wake the Sprite first. Observe the Sprite as `warm` or `cold` in the Fly dashboard without requesting its app URL. Allow the next `schedule` run to make the first request. Check that it succeeds after the idle observation and that the fixture cases reflect the expected updates. GitHub can delay scheduled runs. [Sprite lifecycle](https://docs.sprites.dev/working-with-sprites/) · [GitHub schedule triggers](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#schedule)

The Actions summary reports HTTP status, poll outcome, and counts. `completed` can have zero messages. `skipped` means AgentMail was unconfigured, and `failed` means the poll needs a retry. Both fail the workflow. A failed poll can still leave an unsent draft on a stale case.

Record the deployed revision, the manual and scheduled run links, the UTC time and idle status observed before the scheduled run, and the HTTP statuses, polling outcomes, and synthetic case event and draft counts.

To roll back the schedule, disable **Actions → Tick** or run `gh workflow disable tick.yml`. Cancel any in-progress Tick run if needed. Keep the case data and polling cursor for the next rollout. [Disable or enable a workflow](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/disable-and-enable-workflows)

#### Live tick verification

On 2026-11-29, GitHub Actions targeted the live `moth` Sprite running a clean build of `831ceae878766cdfacd169c1817b2e9dc42c00c2` with an isolated synthetic dataset and the controlled AgentMail inbox. An unauthenticated HTTPS POST from outside Fly reached Moth and returned `401 unauthorized`.

- The [first manual dispatch](https://github.com/Ackberry/moth/actions/runs/46295133214) returned `200` with polling completed. It polled three messages, applied one previously unmatched synthetic progress message, and drafted one nudge. The first case reached **In progress** with one email event and zero drafts. The separate stale case stayed **Submitted** with one nudge event and one unsent draft.
- The [repeat dispatch](https://github.com/Ackberry/moth/actions/runs/46295181490) returned `200` with polling completed and zero new events or drafts. The stale fixture's `updated_at` had been backdated to make it eligible under `STALE_AFTER` again while its last nudge was still within `NUDGE_EVERY`. It kept one unsent nudge. The fixture's `updated_at` was restored afterward.
- The [poll failure drill](https://github.com/Ackberry/moth/actions/runs/46295254001) temporarily pointed the Sprite at an unavailable AgentMail endpoint. Actions reported `500` with polling failed and marked the run failed. The cursor stayed unchanged. After restoring the gateway, the [recovery dispatch](https://github.com/Ackberry/moth/actions/runs/46295285458) returned `200` with polling completed and zero new events or drafts.
- The Sprite reported `cold` at 19:04:05 UTC. A [manual dispatch from idle](https://github.com/Ackberry/moth/actions/runs/46298758182) reached Moth at 19:04:17 UTC and returned `200` with polling completed, zero messages ingested, and zero nudges drafted.
- Verification of GitHub's cron trigger is pending. The workflow is active on `main` and the [Tick history](https://github.com/Ackberry/moth/actions/workflows/tick.yml) has yet to show a scheduled run with the new configuration.

## Configuration

See `.env.example`. Everything is an environment variable. A `.env` file in the working directory is loaded only for keys that are not already set.

## What is real, and what is a stand-in

Real, with no key: the ArcGIS routing, the packet, the on-disk cases, the pages, keyword mail classification, webhook signature checks, and the tick schedule.

Stand-ins until the connector URLs are set (`MOTH_MOCK=true`):

- Jev pole-tag OCR returns nothing, so type the tag or let the map decide.
- The photo verdict treats a larger follow-up file as `fixed` (confidence 0.9) and anything else as `not_fixed` (0.8). The re-photo form can force either verdict while mocks are on.
- Drafts use a fixed template instead of Ollama.
