# Bete
Bus Eta Bot's secret identity

## Developing

### Running tests

* The `DATABASE_URL` should be set appropriately.
* For a local database: `env DATABASE_URL='postgres://localhost/bete_test?sslmode=disable' go test ./...`

### Testing with a real bot

* Create a new bot with [@BotFather](https://t.me/BotFather) on Telegram and
  obtain a bot token.
* Request for API access to [LTA
  DataMall](https://www.mytransport.sg/content/mytransport/home/dataMall.html)
  and obtain an account key.
* Build the server binary: `make`
* Run the server with the `DATAMALL_ACCOUNT_KEY`, `TELEGRAM_BOT_TOKEN` and
  `DATABASE_URL` environment variables:

```
env DATABASE_URL='postgres://localhost/bete_test?sslmode=disable' DATAMALL_ACCOUNT_KEY='xxx' TELEGRAM_BOT_TOKEN='xxx' bin/bete
```

* Start a separate ngrok process to expose the server: `ngrok http 8080`
* Set the bot webhook to the public ngrok URL (use the HTTPS one). Note that
  the path should be `/telegram/updates`

```
curl https://api.telegram.org/bot$bot_token/setWebhook?url=https://xxx/telegram/updates
```

* Find your bot on Telegram and chat with it, you should see HTTP requests
  logged by ngrok and bete.
* For convenience, the Makefile contains a `start` target to build and run the
  server, and a `webhook` target to automatically set the webhook. These both
  need the appropriate environment variables to be set.

### Yearly recap page

The server also serves a per-user yearly recap at `/recap`. Who the user is
comes only from a signed session cookie, never from the URL. How the cookie
gets issued depends on `RECAP_LOGIN`:

* `telegram` (the default): Telegram's OpenID Connect login. The bot's site
  must be listed under **Login Widget > Allowed URLs** in
  [@BotFather](https://t.me/BotFather)'s mini app. This doesn't work on
  `localhost`, and the site must not send `Cross-Origin-Opener-Policy: same-origin`.
* `dev`: a dropdown of every user with their number of events, to preview
  anyone's recap. It is refused unless `ENVIRONMENT=development` is set
  explicitly.

To preview locally:

```
env ENVIRONMENT=development RECAP_LOGIN=dev DATABASE_URL='postgres://localhost/bete_test?sslmode=disable' DATAMALL_ACCOUNT_KEY='xxx' TELEGRAM_BOT_TOKEN='xxx' bin/bete
```

Then open http://localhost:8080/recap. The server binds to `localhost` when
`ENVIRONMENT=development` and to all interfaces otherwise, unless `HOST` is set
(use `HOST=localhost` behind a reverse proxy such as Caddy).

### Generating mocks

* Install `mockgen` binary to `bin/mockgen`: `GOBIN=$PWD/bin go install github.com/golang/mock/mockgen`
* Generate mocks: `go generate`

### Deploying

See [DEPLOY.md](DEPLOY.md).

### Database migrations

* Install `migrate` binary to `bin/migrate`: `GOBIN=$PWD/bin go install -tags postgres github.com/golang-migrate/migrate/v4/cmd/migrate`
* The `postgres` tag is needed to run migrations against Postgres.
* To generate new migrations: `bin/migrate create -dir migrations -ext sql MIGRATION_NAME`
* To run migrations: `bin/migrate -path migrations -database 'postgres://localhost/bete_test?sslmode=disable' up`
