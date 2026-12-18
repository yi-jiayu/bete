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

The `/recap` login uses Telegram's OpenID Connect flow, and its client ID is the number before the `:` in
`TELEGRAM_BOT_TOKEN`. In the @BotFather mini app, choose the bot, then **Login Widget**, and list
`https://bete.jiayu.io` under **Allowed URLs**. The site must not send
`Cross-Origin-Opener-Policy: same-origin`, because the login popup needs cross-window messaging.

Caddy (`/etc/caddy/Caddyfile`, compare with the repo's `Caddyfile`) must route both the webhook and the recap:

```
bete.jiayu.io {
	reverse_proxy /telegram/updates localhost:8080
	reverse_proxy /recap* localhost:8080
}
```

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

The server has no `migrate` binary, so run it from a machine that can reach the production database, such as
through an SSH tunnel, using the same command as in the README:

```sh
bin/migrate -path migrations -database 'postgres://…/bete?sslmode=disable' up
```

Take a database backup first. If `up` fails with `relation "user_activity" already exists`, the database's
`schema_migrations` version is behind the schema that is actually there. Check
`select * from schema_migrations`, then mark the migrations the schema already contains as applied with
`migrate … force <version>` before running `up`. `20260103025653` is the version that creates `user_activity`.

## Checking a release

* `https://bete.jiayu.io/recap` returns 200 and shows the Telegram login button.
* Logging in shows your own recap.
* Port 8080 isn't reachable from outside the host.
