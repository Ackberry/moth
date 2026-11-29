# Fly tick trial

The scheduler POSTs to the existing Sprite on each UTC quarter hour. It waits
up to 90 seconds per request and makes up to two retries, after 5 and 10 seconds.
It exits successfully at a fixed deadline, which Fly's `on-failure` restart
policy honors. Requests in progress are canceled at the deadline. The Sprite
keeps the inbox cursor and case data.

## Prepare

1. Use `sprite info -s moth` to confirm the live HTTPS origin and its
   organization. Check that organization's available allowance in Fly billing
   before creating any resources. Budget for the Machine and metered Sprite
   wake-ups. See [Fly pricing](https://fly.io/pricing/).
2. Choose a dedicated scheduler app name. Use the Sprite's organization when
   creating it. Run the examples below in Bash from the repository root.

   ```bash
   TRIAL_APP='scheduler-app-name'
   FLY_ORG='sprite-organization-slug'
   MOTH_BASE_URL='https://your-sprite.sprites.app'
   fly apps create "$TRIAL_APP" --org "$FLY_ORG"
   ```

3. Stage the existing Sprite bearer credential via stdin. Enter it at the
   hidden prompt with shell tracing disabled. The same credential is used for
   GitHub Tick.

   ```bash
   set +x
   (
     read -r -s -p 'Existing Moth tick bearer secret: ' tick_secret
     printf '\n' >&2
     printf 'MOTH_TICK_SECRET=%s\nMOTH_BASE_URL=%s\n' "${tick_secret:?}" "${MOTH_BASE_URL:?}" |
       fly secrets import --stage --app "${TRIAL_APP:?}"
   )
   ```

## Validate with a short deadline

1. Set `TRIAL_EXPIRES_AT` to a UTC RFC3339 timestamp far enough ahead to
   include a quarter-hour boundary and a restart before expiry. Stage the
   deadline and deploy one scheduler Machine with no public IP or volume.

   ```bash
   printf 'MOTH_TICK_EXPIRES_AT=%s\n' "${TRIAL_EXPIRES_AT:?}" |
     fly secrets import --stage --app "${TRIAL_APP:?}"
   fly deploy --app "${TRIAL_APP:?}" --config deploy/tick/fly.toml \
     --dockerfile deploy/tick/Dockerfile --ignorefile deploy/tick/Dockerfile.dockerignore \
     --ha=false --no-public-ips
   fly machine list --app "$TRIAL_APP"
   ```

2. Record the Machine ID as `TRIAL_MACHINE`. Inspect its configuration with
   `fly machine status "$TRIAL_MACHINE" --app "$TRIAL_APP" -d`. Confirm the
   single shared CPU, 256 MB, restart policy, and absence of services or mounts.
3. Close Sprite sessions and watch the Sprite status without requesting its
   app URL. Keep webhooks and any GitHub runs from waking it during the
   observation. Record when it is idle and when the next Fly timer first
   calls it. Look for HTTP `200`, `poll=completed`, and `success=true` in
   `fly logs --app "$TRIAL_APP" --no-tail`.
4. Restart the Machine shortly before the cutoff with
   `fly machine restart "$TRIAL_MACHINE" --app "$TRIAL_APP"`. Verify that the
   startup log has the same deadline, the process logs expiry, and
   `fly machine status` shows it stopped. Observe at least the next quarter
   hour and confirm no requests from the scheduler. A restart or redeploy
   with the expired value exits without making requests.
5. Use the controlled inbox and synthetic cases from the
   [AgentMail verification](../../README.md#agentmail-setup-and-verification).
   Check that a retry or repeat tick leaves one inbox event for each fixture
   message and at most one unsent follow-up draft for the stale fixture
   during `NUDGE_EVERY`. Confirm a missing or invalid bearer receives
   `401` and a failed poll is visible as HTTP `500` and `poll=failed`.
   Keep credentials, report details, and inbox text out of verification notes.

## Activate for seven days

Confirm that [`tick.yml`](../../.github/workflows/tick.yml) on the default
branch has only `workflow_dispatch`. Let any already-started Tick run finish
before activating the pilot.

Record a UTC activation timestamp and its fixed deadline. The following
prints both timestamps with exactly 168 hours between them. Stage the
printed expiry and deploy using the same app and command above. Fly can
update the short trial's Machine configuration while leaving it stopped.
If it is stopped after deploy, start it with
`fly machine start "$TRIAL_MACHINE" --app "$TRIAL_APP" --wait`. Confirm the
app has exactly one running Machine and the scheduler logs the recorded
expiry. Keep that deadline on all restarts and redeploys during the pilot.

```bash
python3 - <<'PY'
from datetime import datetime, timedelta, timezone

activation = datetime.now(timezone.utc)
print("Activation (UTC):", activation.strftime("%Y-%m-%dT%H:%M:%SZ"))
print("Expiry (UTC):    ", (activation + timedelta(hours=168)).strftime("%Y-%m-%dT%H:%M:%SZ"))
PY
```

## Roll back or finish

For early rollback, stop the trial Machine with
`fly machine stop "$TRIAL_MACHINE" --app "$TRIAL_APP"` and confirm it is
stopped. Use manual GitHub dispatch for polling. If early rollback calls for
resuming automatic polling, restore the `schedule` trigger with cron
`7,22,37,52 * * * *` to `tick.yml` and verify it on the default branch.

For normal expiry, verify that the stopped Machine stays stopped, that its
quarter-hour requests cease, and that GitHub still offers manual dispatch.
Keep automatic polling off. Record the UTC times, Machine state, and tick
summary evidence before removing the stopped Machine with
`fly machine destroy "$TRIAL_MACHINE" --app "$TRIAL_APP"`. Confirm the
dedicated app has no Machines. Remove the trial-only app to clear the staged
secrets after confirming the app name. Record the cleanup on
[issue #28](https://github.com/Ackberry/moth/issues/28).
