# Moth plan

Moth is a Tampa streetlight follow-up agent for [Fly.io Hacksgiving](https://fly.io/hacksgiving).

**Tagline:** Report it once. We follow it until it's actually fixed.

## Deadline and submission

- Deadline: Sunday, 29 Nov 2026, 11:59 PM PT (2:59 AM ET Monday, 30 Nov 2026).
- Submit the [Hacksgiving Google Form](https://docs.google.com/forms/d/e/1FAIpQLSfZ_xearoDOSRXI3VjAbM4BJlObUdxSFO0SDwyZ8G6M2lapRQ/viewform).
- Post about the project on X, tagging [@flydotio](https://x.com/flydotio).

## What Moth does

A person uploads a photo and a location. Moth looks up who owns the pole, prepares a packet, and stores the case. The TECO helper fills the form from the packet in the reporter's browser and hands it back for review and submission. Tampa Connect, Hillsborough County, and FDOT use the copy-paste packet. Replies land in an AgentMail inbox. A scheduled tick reads that inbox, records confirmations and closures, and drafts a nudge when a case goes stale. When an agency says the work is closed, the case page asks for a new photo and a vision model says `fixed` or `not_fixed`.

## Rules

- Fill the agency form with the available report details and advance through intermediate steps. At any CAPTCHA, pause for the human to complete it in the same browser session, then resume filling.
- Stop before final submission and let the human review and edit every entered value. The human presses Submit. Keep the copy-paste packet available if assisted filling cannot finish. None of the agencies accept reports by email.
- Save nudges, re-photo requests, and reopen notes as drafts for human review and sending. If Ollama fails or returns a blank draft, use the built-in template and show a notice on the case.
- Reports to government agencies must be genuine.
- No forced sponsor glue. Use AgentMail, Jev, Ollama, and Sprites only where they do real work.
- Keep City `POLEID` values such as `FW56` out of TECO inventory queries and the TECO pole-number field. TECO accepts an intersection or landmark when the pole number is unavailable. [TECO outage form](https://www.tampaelectric.com/forms/residential/streetlightout/)
- Hillsborough County (HCFL) account setup is deferred ("I'll do the HCL later").

## Routing

Search radius defaults to 40 meters (`INVENTORY_RADIUS_M`, `ROAD_RADIUS_M`).

1. A 6 or 10 digit tag is a TECO `Legacy_Grid_Number`. Anything with a letter, such as `FW56`, is a City `POLEID` and is never put in a TECO `where` clause.
2. Otherwise the nearest pole in either inventory wins.
3. If the matched City inventory record names Tampa Electric in `MAINTAINEDBY`, route the report to TECO. A valid 6- or 10-digit `LEGACYGRID` supplies the TECO pole number. If the grid is missing or invalid, the packet answers `No` to the pole-identification question, leaves the pole-number field empty, and provides the available location or pinned coordinates.
4. If neither inventory hits, the Hillsborough roadway layer field `authrty` decides: `H` county, `S` FDOT, `C` city, `X` private. A private driveway that meets a public road at the same point loses to the public road. City limits and FDOT RCI are checked as well and recorded on the case. They do not override a county road inside the city.

Layers:

- TECO, TrafficManagementViewer layer 21: `https://arcgis.tampagov.net/arcgis/rest/services/Transportation/TrafficManagementViewer/MapServer/21` (`Legacy_Grid_Number`)
- City: `https://arcgis.tampagov.net/arcgis/rest/services/Transportation/StreetLightsCOT/FeatureServer/0` (`POLEID`, `MAINTAINEDBY`, `LEGACYGRID`)
- Roads: `https://gisdextweb1.hillsboroughcounty.org/arcgis/rest/services/Hosted/Roads_and_Transportation/FeatureServer/1/query` (`authrty`)
- City limits: `https://arcgis.tampagov.net/arcgis/rest/services/AdministrativeArea/TampaBoundary/FeatureServer/0/query`
- FDOT RCI layer 15: `https://gis.fdot.gov/arcgis/rest/services/RCI_Layers/FeatureServer/15/query` (sent with a browser User-Agent; the server answers 403 without one)

Recorded sample points (28 Nov 2026):

| Place | Coordinates | Decision |
| --- | --- | --- |
| Fowler Ave and 51st | 28.054591, -82.398268 | TECO legacy grid `2714845261` |
| City pole FW56 | 28.054706, -82.409000 | Tampa Connect. The tag `FW56` is never sent to TECO |
| E Fletcher Ave | 28.06911, -82.40776 | County road (`authrty` H), even though the point is inside the city limits |

## Stack

Go 1.22, one binary (`cmd/moth`), cases and photos on disk under `DATA_DIR`.

- **Sprites.** Persistent microVM with a durable disk and a public URL (private by default). A request to the URL wakes the Sprite. A service started with `--http-port` starts on that request. A Sprite cannot wake itself, so scheduled work uses an outside timer: GitHub Actions cron in `.github/workflows/tick.yml` POSTs `/tick` every 15 minutes.
- **AgentMail** through the Sprites gateway (`https://api.sprites.dev/v1/gateway/<connection_id>/`). Known gaps: webhooks cannot be created through the gateway (set one up once in the AgentMail console, pointed at `https://<sprite-host>/webhook/agentmail`); attachments are blocked; message IDs containing `=` are rejected, so Moth reads threads instead of message URLs.
- **Jev** (TypeSafe): `POST /v1/systemone` for typed decisions and image reading (`TypeSafe-Danger-Zone-Images: true`). Pole tags are choice questions. Fixed / not fixed is one choice question over the before and after images. Needs prepaid credits.
- **Ollama Cloud:** `POST /api/chat` with `"stream": false` for email draft text. Models run on Ollama's servers; nothing to download.

Provider API keys stay off the Sprite. The gateway adds them. Configuration is environment variables; see `.env.example`.

## Status (as of `89499fb` on `main`)

Already in the repo and working without keys:

- Live ArcGIS routing and packet writing
- On-disk cases, the first web UI, `moth seed`, and `moth demo-mail`
- Keyword mail classification and webhook signature checks
- The `/tick` handler and the GitHub Actions workflow file

Deployment and integration status

- [x] Moth runs on a private Sprite. After a confirmed fresh VM boot, the service started automatically and the seeded case and photo were intact.
- [x] Jev and Ollama are live on the private Sprite. Synthetic fixtures verified pole-tag reading, both photo verdicts, a live draft, and the template fallback.
- [ ] AgentMail intake is pending.
- [x] Owner-only case access and revocable sharing are implemented ([#2](https://github.com/Ackberry/moth/issues/2)).
- [ ] `tick.yml` is in the repo but cannot run usefully until `MOTH_BASE_URL` and `MOTH_TICK_SECRET` are set and the Sprite is reachable.
- [ ] No real streetlight report has been filed, and no real agency email has landed in the inbox.
- [x] TECO assisted filling and browser handoff are implemented and exercised with local form fixtures.
- [ ] Verify the TECO helper with a real report and build adapters for Tampa Connect, Hillsborough County, and FDOT.

## Remaining plan

### Saturday — accounts, connectors, one real report

- [ ] Create accounts: Fly.io, AgentMail, TypeSafe (Jev), Ollama. HCFL later.
- [x] Create a private Sprite, install the Linux binary and `scripts/sprite-run.sh`, configure `/home/sprite/moth.env`, and register the mock service with `--http-port 8080`.
- [ ] Verify owner-only access on the deployed service. Set `MOTH_TICK_SECRET`, enable webhook verification, and set `MOTH_DEMO=false` before making the URL public.
- [x] Grant the Sprite access to TypeSafe and Ollama, set their gateway URLs, and turn `MOTH_MOCK=false`.
- [ ] Add the AgentMail connector and grant the Sprite access for inbound mail.
- [ ] In the AgentMail console, point a `message.received` webhook at `/webhook/agentmail` and store the `whsec_...` secret.
- [ ] Add repository secrets `MOTH_BASE_URL` and `MOTH_TICK_SECRET` so the 15-minute tick can wake the Sprite.
- [ ] File one real report. Use assisted filling if available, with the copy-paste packet as a fallback. The human reviews the completed form and presses Submit.

### Sunday — demo and submit

- [ ] Polish the UI enough for a two-minute demo.
- [ ] Record the demo. Use the Bruce B. Downs and Holly Dr lighting story, worded carefully: the meeting minutes say the main concern was "largely addressed."
- [ ] Post on X, tagging @flydotio.
- [ ] Submit the Google Form.

## Commands

```bash
cp .env.example .env
go test ./...
go run ./cmd/moth                 # http://127.0.0.1:8080
MOTH_DEMO=true DATA_DIR=./demo-data go run ./cmd/moth seed
MOTH_DEMO=true DATA_DIR=./demo-data go run ./cmd/moth serve
MOTH_DEMO=true DATA_DIR=./demo-data go run ./cmd/moth demo-mail -case demo-fowler
go build -o moth ./cmd/moth
```

`POST /tick` (Bearer `MOTH_TICK_SECRET`) lists recent threads, matches them to cases, and drafts a nudge when a submitted case has been quiet for `STALE_AFTER` (default 72h). Nudges are at least `NUDGE_EVERY` apart (default 24h).
