# Alert relay

Railway sends the alerts of every environment in a project to one webhook, and
cannot limit a webhook to one environment. This service receives that webhook
and posts each alert to the Discord channel for its environment.

| `resource.environment.name` | Channel |
| --- | --- |
| exactly `stage` | stage |
| anything else, missing, or a body that is not a JSON object | production |

It is a Go module of its own, standard library only. It is not part of the
backend module or the backend image. It runs in its own Railway project, so an
outage in the watched project does not take the alerts down with it.

## Endpoints

- `POST /railway` takes the alert. The `X-Relay-Secret` header must hold the
  shared secret.
- `GET /health` answers 200. It does not check Discord.

| Answer | Meaning |
| --- | --- |
| 204 | Discord confirmed the message |
| 200 | Discord refuses the stage webhook (401, 403 or 404); the alert was dropped |
| 400 | the body could not be read |
| 401 | the secret is missing or wrong |
| 404 | the path is neither `/railway` nor `/health` |
| 405 | the method is not `POST` |
| 413 | the body is over 1 MiB |
| 502 | Discord did not confirm the message, for any other reason or channel |

## Variables

| Name | Value |
| --- | --- |
| `RELAY_SECRET` | the shared secret, for example from `openssl rand -hex 32` |
| `DISCORD_PRODUCTION_WEBHOOK` | webhook URL of the production alerts channel |
| `DISCORD_STAGE_WEBHOOK` | webhook URL of the stage alerts channel |
| `PORT` | port to listen on; Railway sets it; 8080 when unset |

The service refuses to start when one of the first three is missing, when a
webhook is not an `https://discord.com/api/webhooks/...` or
`https://discordapp.com/api/webhooks/...` URL, or when both are the same
webhook. It also refuses a secret that starts or ends with white space. Its log
names the variable and never the value.

## Deploy

1. In a Railway project other than the watched one, create a service from this
   repository with the root directory `ops/alert-relay`. Railway builds the
   `Dockerfile` there. Set the watch path to `/ops/alert-relay/**`, so that
   other merges do not restart the relay.
2. Set the three variables above. Set the health check path to `/health`.
3. Give the service a public domain and open `/health` on it.
4. Send a stage and a production test alert with `curl`, as below, and check
   that each one answers 204 and reached its channel.
5. In the watched project, set the webhook URL to
   `https://<relay domain>/railway`, add the header `X-Relay-Secret` with the
   secret, and press Test Webhook.

```sh
curl -i https://<relay domain>/railway \
  -H "X-Relay-Secret: $RELAY_SECRET" \
  -d '{"type":"Deployment.failed","severity":"WARNING","resource":{"environment":{"name":"stage"}}}'
```

## What to expect from Railway

From [Railway's webhook docs](https://docs.railway.com/observability/webhooks),
read on 2026-12-23:

- A delivery that does not get a 2xx or 3xx is retried up to 3 times. After
  that the alert reaches no channel. The relay's log then has a line for each
  attempt: `alert not delivered` when Discord did not confirm it, or
  `alert refused` with the reason for a 400, 401, 404, 405 or 413. A 404 or 405
  is logged only when the request held the secret.
- After 100 failures in 6 hours, Railway stops sending to the URL for 24 hours.
  Every answer outside 2xx and 3xx counts, whichever environment the alert came
  from, so stage failures can stop production alerts too.
  - A deleted or wrong stage webhook does not count. The relay drops the alert,
    answers 200, and logs `stage webhook refused: alert dropped`.
  - A long Discord outage, a wrong secret or a deleted production webhook can
    still cause the pause. Act on the first `alert not delivered` or
    `alert refused` line.
- When Discord accepts a message but its answer is late, the retry posts the
  alert a second time.

Railway documents the payload of a deployment event only. The message for any
other event, and for a payload without an environment name, also lists up to 15
of the remaining values. When a payload has no environment name, the log line
`payload has no environment name` lists the payload's key paths, without values.

## Test

```sh
cd ops/alert-relay
go vet ./...
go test -race ./...
docker build -t alert-relay .
```

CI does not run these tests. Run them after every change to this folder, before
you push.
