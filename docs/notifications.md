# Notifications

Drydock can tell you about updates, failures, and rollbacks on Discord, Slack,
ntfy, by email, or through a webhook to anything else.

- [How it is set up](#how-it-is-set-up)
- [Discord](#discord)
- [Slack](#slack)
- [ntfy](#ntfy)
- [Email](#email)
- [Webhook](#webhook)
- [Choosing which messages you get](#choosing-which-messages-you-get)
- [Testing](#testing)

## How it is set up

Notifications go in a config file for Drydock, `drydock.yaml`. Its web
addresses and passwords stay in `.env`, the file that only you can read. Steps
1 and 2 are needed once; then add the service you want from the sections
below. The steps assume the [server install](install.md#install-on-a-server),
in the `drydock` folder.

### Step 1: a config file for Drydock

Create an empty `drydock.yaml`, readable by Drydock:

```bash
touch drydock.yaml
chmod 644 drydock.yaml
```

### Step 2: give it to Drydock

Create `docker-compose.override.yml`. Compose merges it into the main Compose
file automatically:

```yaml
services:
  drydock:
    volumes:
      - ./drydock.yaml:/etc/drydock/config.yaml:ro
    environment:
      DISCORD_WEBHOOK_URL: ${DISCORD_WEBHOOK_URL:-}
```

The `environment` lines pass secrets from `.env` into Drydock. Compose passes
only the variables listed there, so add a line for each one you use, such as
`SLACK_WEBHOOK_URL` or `SMTP_PASSWORD`.

### Step 3: add a service, check, and restart

Add the service's section to `drydock.yaml` and its secret to `.env`, as shown
below. Then:

```bash
docker compose run --rm drydock validate   # "configuration valid"
docker compose up -d
```

Several services can be listed under `notifications:` at once.

## Discord

1. In Discord, open **Server Settings → Integrations → Webhooks → New
   Webhook**, choose the channel, and click **Copy Webhook URL**.
2. Add the URL to `.env`:

   ```bash
   echo 'DISCORD_WEBHOOK_URL=https://discord.com/api/webhooks/...' >> .env
   ```

3. In `drydock.yaml`:

   ```yaml
   notifications:
     - type: discord
       url: ${DISCORD_WEBHOOK_URL}
       events: [failure, rollback, update]
   ```

Each run arrives as one message: a summary line (which is also what phone
notifications show) and a card coloured by the worst outcome, red for
failures, amber for rollbacks, green for updates and blue for updates still
waiting. The card lists containers under **Failed**, **Rolled back**,
**Updated** and **Waiting**, with the reason under each one that did not
update, and counts the ones already up to date:

```text
Drydock · 1 failed · 2 updated

Failed (1)
beszel-agent · henrygd/beszel-agent:latest
└ registry check: registry docker.io denied access to henrygd/beszel-agent …

Updated (2)
jellyfin · jellyfin/jellyfin:latest · 4f1c2a9be3d0 → 9a7e01c44b12
uptime-kuma · louislam/uptime-kuma:1 · 1b2c3d4e5f60 → 77aa88bb99cc

Up to date: 14
```

Long runs end with "… and N more". Messages never mention or ping anyone.

## Slack

1. In Slack, create an app with an
   [incoming webhook](https://api.slack.com/messaging/webhooks) for your
   channel and copy its URL.
2. Add it to `.env`, and add `SLACK_WEBHOOK_URL: ${SLACK_WEBHOOK_URL:-}` under
   `environment` in `docker-compose.override.yml`:

   ```bash
   echo 'SLACK_WEBHOOK_URL=https://hooks.slack.com/services/...' >> .env
   ```

3. In `drydock.yaml`:

   ```yaml
   notifications:
     - type: slack
       url: ${SLACK_WEBHOOK_URL}
       events: [failure, rollback, update]
   ```

Messages look like the Discord ones: a summary line and a coloured card with
a section per outcome. They also work on Slack-compatible servers such as
Mattermost and Rocket.Chat. Container names and errors can never mention or
ping anyone.

## ntfy

[ntfy](https://ntfy.sh) sends push notifications to your phone. Install the app
and subscribe to a topic with a name nobody will guess, because anyone who
knows a topic on ntfy.sh can read it.

```yaml
notifications:
  - type: ntfy
    url: https://ntfy.sh/drydock-k8f3x9q2
    events: [failure, rollback, update]
```

The title sums the run up, such as `Drydock: 1 failed · 2 updated`, and the
message lists the containers by outcome:

```text
Failed (1)
  • beszel-agent · henrygd/beszel-agent:latest
    registry check: registry docker.io denied access to henrygd/beszel-agent …

Updated (2)
  • jellyfin · jellyfin/jellyfin:latest
    4f1c2a9be3d0 → 9a7e01c44b12

Up to date: 14
```

Failures and rollbacks arrive with high priority, and the icon shows the worst
outcome: 🚨 failed, ↩️ rolled back, ✅ updated, ⏳ waiting. For a protected topic or your own ntfy
server, add an access token: put `NTFY_TOKEN=tk_...` in `.env`, list
`NTFY_TOKEN: ${NTFY_TOKEN:-}` in the override file, and add:

```yaml
    headers:
      Authorization: Bearer ${NTFY_TOKEN}
```

## Email

Put the mail account's password in `.env` as `SMTP_PASSWORD`, list
`SMTP_PASSWORD: ${SMTP_PASSWORD:-}` in the override file, and add:

```yaml
notifications:
  - type: email
    url: smtps://smtp.example.com:465
    username: drydock@example.com
    password: ${SMTP_PASSWORD}
    from: Drydock <drydock@example.com>
    to: [you@example.com]
    events: [failure, rollback]
```

- Use `smtps://` with port 465, or `smtp://` with port 587. Your mail provider's
  help pages list which one it uses.
- The connection is always encrypted when a password is sent, and the server's
  certificate is checked.
- Gmail and many others need an *app password* instead of your normal one.
- `to` can list several addresses: `[you@example.com, team@example.com]`.

The subject sums the run up, such as `Drydock: 1 failed · 2 updated`. The
message is a card with a coloured section per outcome, and a plain text copy
for mail apps that do not show HTML.

## Webhook

For anything else, Drydock can send the full report as JSON to a web address:

```yaml
notifications:
  - type: webhook
    url: https://example.com/hooks/drydock
    headers:
      Authorization: Bearer ${WEBHOOK_TOKEN}
    events: [failure, rollback, update]
```

The report looks like this:

```json
{
  "started_at": "2026-12-04T04:00:00Z",
  "duration": "12.4s",
  "dry_run": false,
  "updated": 1,
  "failed": 0,
  "rolled_back": 0,
  "up_to_date": 4,
  "pending": 0,
  "results": [
    {"container": "web", "image": "ghcr.io/acme/web:latest", "status": "updated",
     "old_image_id": "sha256:...", "new_image_id": "sha256:..."}
  ]
}
```

A rollback you start yourself also has `"manual": true`.

## Choosing which messages you get

`events` decides which checks send a message. Without `events`, every check
does, even when nothing changed: four messages a day with the default
schedule.

| Event | You get a message when |
|---|---|
| `update` | at least one container was updated |
| `failure` | an update failed, or failed and was rolled back automatically |
| `rollback` | a container was rolled back, automatically or by you |
| `success` | nothing failed |

`[failure, rollback, update]` is a good start: you hear about every change and
every problem, and nothing else. For problems only, use `[failure]`.

## Testing

To get a message right away, add `success` to `events` for a moment, then run a
check:

```bash
docker compose run --rm drydock check
```

Remove `success` again afterwards and restart with `docker compose up -d`.

If no message arrives, see what the service answered:

```bash
docker compose run --rm drydock validate
docker compose logs drydock | grep -i notification
```

A typo in a setting or an event name is reported by `validate`. A wrong web
address or password shows up in the logs.
