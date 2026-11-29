# TeleForwardBot

Reads posts from Telegram channels you subscribe to (user account, MTProto) and re-sends the full content (text, entities, photos, video, documents, voice, stickers, albums) to chosen groups through a bot (Bot API). Content is re-uploaded, not forwarded, so the "Forwarded from" header does not appear. Control is through the bot's inline keyboards. State lives in Postgres; run a single replica.

## Prerequisites

- Docker Swarm (`docker swarm init` on a manager node).
- PostgreSQL reachable from the swarm.
- A Telegram bot from @BotFather (bot token).
- An API id and hash from https://my.telegram.org (a user account is needed for the reader).

## Setup

1. Create `.env` next to `stack.yml` and fill in every value (no Docker secrets are used; `stack.yml` loads it with `env_file`):

   ```sh
   cp .env.example .env
   ```

2. Build and push the image, then deploy:

   ```sh
   docker build -t registry.int.flappeh.my.id/forwarderbot:latest .
   docker push registry.int.flappeh.my.id/forwarderbot:latest
   docker stack deploy -c stack.yml forwarder
   ```

   Check health with `docker service ls` and `docker service logs forwarder`.

## Configuration

| Variable | Default | Notes |
|---|---|---|
| `API_ID` | (required) | Telegram API id |
| `API_HASH` / `_FILE` | (required) | Telegram API hash |
| `BOT_TOKEN` / `_FILE` | (required) | Bot API token |
| `BOT_PASSWORD` / `_FILE` | (required) | Password used to claim ownership |
| `DATABASE_URL` / `_FILE` | (required) | pgx connection URL |
| `HEALTH_ADDR` | `:8080` | `/healthz` listen address |
| `CATCHUP_INTERVAL` | `2m` | How often history is re-checked for missed posts |

Any variable can be given as `NAME_FILE=/path`, in which case the trimmed file contents are used.

## First run

1. Open a private chat with your bot and send `/login <password>`. You become the owner.
2. In the bot menu, tap **Login reader** and follow the prompts (phone, code with dashes such as `1-2-3-4-5`, then 2FA password if set).
3. **Sources** > **Add source** and pick a channel you subscribe to.
4. Add the bot as admin to the target group or channel. It appears under **Targets**.
5. Open the source, toggle the target on (creates a route). Optionally set Allow/Block keywords or pause the route.

## Development

```sh
go build ./...
go vet ./...
go test ./...
```
