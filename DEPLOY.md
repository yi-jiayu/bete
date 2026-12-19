# Deploying and upgrading

The server is too small to build on, so the binary is cross-compiled locally and copied over. It has no cgo
dependencies, so `CGO_ENABLED=0` works. Commands below assume SSH access to the host as `bete@bete`, and
as `root@bete` for Caddy.

## Configuration

The service reads `/home/bete/bete/.env` (see [INSTALL.md](INSTALL.md)). Beyond the bot and database settings:

| Variable | Production value | Why |
|---|---|---|
| `ENVIRONMENT` | `production` | Enables `Secure` session cookies and forbids the dev login. |
| `HOST` | `localhost` | `production` otherwise binds all interfaces. Caddy is the only public entry point. |
| `RECAP_LOGIN` | unset | Defaults to `telegram`. `dev` is refused unless `ENVIRONMENT=development`. |
| `METRICS_ADDR` | unset | Defaults to `localhost:9091`. Must not be reachable from outside the host. |
| `RECAP_PILOT_USER_IDS` | unset | Comma-separated Telegram user IDs to nudge about their recap. See below. |
| `RECAP_NUDGE_PERCENT` | unset | 0 to 100: the percentage of users to nudge about their recap. See below. |
| `RECAP_URL` | `https://bus.jiayu.io/recap` | The link in the messages that tell users about their recap. Without it nobody is told. |

The `/recap` login uses Telegram's OpenID Connect flow, and its client ID is the number before the `:` in
`TELEGRAM_BOT_TOKEN`. In the @BotFather mini app, choose the bot, then **Login Widget**, and list
`https://bus.jiayu.io` under **Trusted Origins**. **Redirect URLs** are for the
redirect-based OIDC flow, which the bot doesn't use: its pages open Telegram's login popup and get the ID token back
in the page. The site must not send
`Cross-Origin-Opener-Policy: same-origin`, because the login popup needs cross-window messaging.

The privacy policy is `messages/privacy.html`, embedded at build time. The site serves it at `/privacy`, and the bot
sends it in reply to `/privacy`. It links to the home page for downloading or deleting data. In @BotFather, set the
bot's privacy policy URL to `https://bus.jiayu.io/privacy`, so the **Privacy Policy** button on the bot's profile
opens the page. Without a URL, Telegram sends `/privacy` only if it's in the bot's command list, and otherwise shows
its own standard bot privacy policy.

Caddy (`/etc/caddy/Caddyfile`, compare with the repo's `Caddyfile`) forwards everything to the bot, which serves only
its public routes on that port. The site and the Telegram webhook (`https://bus.jiayu.io/telegram/updates`) are on
`bus.jiayu.io`. The old domain, `bete.jiayu.io`, permanently redirects there, keeping the path and query, so old
links still work.

```
{
	metrics
}

bus.jiayu.io {
	log
	reverse_proxy localhost:8080
}

bete.jiayu.io {
	redir https://bus.jiayu.io{uri} permanent
}

http://localhost:2020 {
	bind 127.0.0.1
	metrics
}
```

`log` writes JSON access logs to stderr, so they go to journald with Caddy's other logs
(`journalctl -u caddy`) and share its size and retention limits. Caddy redacts `Cookie`, `Set-Cookie` and
`Authorization` headers by default; don't turn on `log_credentials`.

The bot's metrics are on a separate listener, `localhost:9091` (`curl localhost:9091/metrics` on the host). Caddy's
own Prometheus metrics (request counts, latencies and sizes, and upstream health) are on `localhost:2020/metrics`,
because the admin API that would normally serve them is off. A site address doesn't stop Caddy listening on every
interface, so `bind 127.0.0.1` is what keeps port 2020 off the public one. Never proxy either of them.

After editing it, run `caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile`, then
`systemctl reload caddy` as root.

## Release

1. Commit, because the binary reports the current short commit hash.
2. Build: `make build-linux`, which writes `cmd/bete/bete_linux_amd64`.
3. Copy it next to the previous releases, then switch the symlink that the service runs:

   ```sh
   commit=$(git rev-parse --short HEAD)
   scp cmd/bete/bete_linux_amd64 bete@bete:/home/bete/bete/bin/bete.$commit
   ssh bete@bete "cd /home/bete/bete/bin && chmod +x bete.$commit && ln -sfn bete.$commit bete.tmp && mv -T bete.tmp bete"
   ```

4. Run any new migrations (below) before or right after the restart.
5. Restart and read the log:

   ```sh
   ssh bete@bete 'systemctl --user restart bete-server; sleep 3; systemctl --user is-active bete-server; journalctl --user -u bete-server -n 20 --no-pager'
   ```

   A healthy start logs `listening on localhost:8080`.

To roll back, point the `bete` symlink in `bin/` at the previous `bete.<commit>` file and restart.

## Migrations

The server has no `migrate` binary, so cross-compile one and run it on the host with the migrations from the
commit being released. The database URL comes from the service's `.env`, so it never appears on a command
line or in the shell history.

1. Back up the database. The dump contains user data, so keep it on the host:

   ```sh
   ssh bete@bete 'mkdir -p ~/backups && cd /home/bete/bete && set -a && . ./.env && set +a && pg_dump "$DATABASE_URL" > ~/backups/bete_$(date +%Y%m%d_%H%M%S).sql'
   ```

2. Build `migrate` and copy it with the migrations to a temporary directory:

   ```sh
   CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags postgres -o /tmp/migrate github.com/golang-migrate/migrate/v4/cmd/migrate
   ssh bete@bete 'mkdir -p ~/migrate-run' && scp /tmp/migrate bete@bete:migrate-run/migrate && scp -r migrations bete@bete:migrate-run/
   ```

3. Check the current version, then apply the new migrations:

   ```sh
   ssh bete@bete 'cd ~/migrate-run && set -a && . /home/bete/bete/.env && set +a &&
     ./migrate -path migrations -database "$DATABASE_URL" version &&
     ./migrate -path migrations -database "$DATABASE_URL" up'
   ```

4. Remove the temporary directory: `ssh bete@bete 'rm -rf ~/migrate-run'`.

If `up` fails with `relation "user_activity" already exists`, the database's `schema_migrations` version is
behind the schema that is actually there. Mark the migrations the schema already contains as applied with
`migrate … force <version>` before running `up`. `20260103025653` is the version that creates `user_activity`.

Afterwards, `select version, dirty from schema_migrations` should show the newest migration and `f`.

## Telling users about their recap

Which year's recap `/recap` shows follows the calendar, so nothing needs changing each year: from 1 December it is
the current year, until then the year before. Users are told about it in two ways, and each user is told at most
once per year (`user_notices`, key `recap-<year>`):

* **Nudge.** From 20 December to the end of January, the bot sends a one-time message after a user next
  checks a bus stop, if they used the bot on at least 5 days of the recap year. It needs `RECAP_URL`. To roll it out gradually,
  set `RECAP_PILOT_USER_IDS` to a few user IDs, `RECAP_NUDGE_PERCENT` to a percentage, or both: then only the
  pilot users, plus users whose ID mod 100 is below the percentage, are nudged. The same users stay in as the
  percentage goes up. The other conditions still apply to all of them. Unset both to nudge everyone.
* **Blast.** `recapblast` messages everyone with at least 20 active days who used the bot since 1 October of the
  recap year. Run it once, after the release that includes the nudge:

  ```sh
  make build-linux
  scp cmd/recapblast/recapblast_linux_amd64 bete@bete:/home/bete/recapblast
  ssh bete@bete 'chmod +x ~/recapblast && cd /home/bete/bete && set -a && . ./.env && set +a && ~/recapblast -dry-run'
  ssh bete@bete 'cd /home/bete/bete && set -a && . ./.env && set +a && ~/recapblast'
  ssh bete@bete 'rm ~/recapblast'
  ```

  It runs from `/home/bete/bete` because it needs `tour.yaml` from there. The dry run prints the user IDs it would message. A rerun skips users already messaged, and retries ones
  that couldn't be reached. `-min-days` and `-since YYYY-MM-DD` change who is included.

Views of the recap are recorded in `user_activity` as `recap_viewed`, and how the story cards were finished as
`recap_story`. For example, how many of the users told about their recap went on to view it:

```sql
select n.via, count(distinct n.user_id) as told, count(distinct a.user_id) as viewed
from user_notices n
left join user_activity a on a.user_id = n.user_id and a.type = 'recap_viewed' and a.ts >= n.sent_at
where n.notice = 'recap-2026'
group by n.via;
```

## Checking a release

* `https://bus.jiayu.io/recap` returns 200 and shows the Telegram login button.
* Logging in shows your own recap.
* `/privacy` returns 200 and shows the privacy policy.
* Port 8080 isn't reachable from outside the host.
* `https://bus.jiayu.io/metrics` returns 404, and `curl localhost:9091/metrics` on the host returns metrics.
* `curl -s localhost:2020/metrics | grep caddy_http_requests_total` on the host shows request counts.
