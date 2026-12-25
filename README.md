# Pacetion

Project management for software teams, on your own server. One binary contains the web app, the API and the background worker. The only other thing it needs is PostgreSQL.

Pacetion is at an early stage. Today you can install it, create the first account, create workspaces, invite people, manage their roles, and change the settings of workspaces and accounts.

## Install

You need a server with Docker and the Compose plugin.

1. Get the code and create the configuration. The loop fills in random secrets.

   ```sh
   git clone https://github.com/Moccilabs/pacetion.git && cd pacetion
   cp .env.example .env && chmod 600 .env
   for name in PACETION_SECRET_KEY PACETION_INTERNAL_SECRET PACETION_DB_OWNER_PASSWORD PACETION_DB_APP_PASSWORD; do
     sed -i "s/^$name=.*/$name=$(openssl rand -hex 32)/" .env
   done
   ```

   Set `PACETION_BASE_URL` in `.env` to the address people will open.

2. Start it. The first start builds the image, which needs internet. Running it does not.

   ```sh
   docker compose up -d --wait
   ```

3. Open the address and create the first account. It asks for the setup token from the server log:

   ```sh
   docker compose logs app | grep setup_token
   ```

   Each restart prints a new token until the first account exists. That account is the admin of the installation.

### HTTPS

Put a reverse proxy with a certificate in front of the port, such as Caddy, nginx or Traefik, and set `PACETION_BASE_URL` to the `https://` address. Without HTTPS, passwords travel unencrypted. Use plain `http://` only to try Pacetion on your own machine.

### Email

Set `PACETION_SMTP_URL` and `PACETION_MAIL_FROM` to send invites and links for new passwords by email. Without them, whoever invites someone gets a link to pass on, and you make reset links with a [command](#commands).

The connection to the mail server is always encrypted: `smtp://` uses STARTTLS and fails if the server does not offer it, `smtps://` uses TLS from the start. Sign-in uses the user name and password from the URL. Write special characters in them percent-encoded, for example `%40` for `@`.

### Configuration

| Variable | Used by | Meaning |
|---|---|---|
| `PACETION_BASE_URL` | app | Public address, for example `https://pacetion.example.com` |
| `PACETION_SECRET_KEY` | app | Encrypts stored credentials and signs links, at least 32 characters. Back it up separately. Changing it ends all open invites, join links and reset links |
| `PACETION_INTERNAL_SECRET` | app | Authenticates internal services, at least 32 characters |
| `PACETION_DATABASE_URL` | app, migrate | PostgreSQL URL of the limited role. `migrate` creates this role |
| `PACETION_OWNER_DATABASE_URL` | migrate | PostgreSQL URL of the role that owns the tables |
| `PACETION_SMTP_URL` | app, worker | Optional mail server, for example `smtp://user:password@smtp.example.com:587` |
| `PACETION_MAIL_FROM` | app, worker | Sender of all email, for example `Pacetion <pacetion@example.com>`. Required with `PACETION_SMTP_URL` |
| `PACETION_LISTEN_ADDR` | app | Optional, default `:8080` |
| `PACETION_LOG_LEVEL` | all | Optional: `debug`, `info`, `warn` or `error` |

Compose builds both database URLs from the passwords in `.env`.

### Commands

| Command | What it does |
|---|---|
| `pacetion migrate` | Updates the database schema and the limited role, then exits |
| `pacetion serve` | Serves the web app and API, and runs background jobs. `-worker=false` leaves the jobs to `worker` |
| `pacetion worker` | Runs background jobs only |
| `pacetion reset-password <email>` | Prints a link with which this user can choose a new password. It works once, for 1 hour. Use it when someone forgot their password and the installation sends no email |
| `pacetion restore-workspace <slug>` | Brings back a workspace that its owner deleted in the last 90 days, with its members. The slug is the workspace's part of the URL |

With Compose, run them in the container of the app:

```sh
docker compose exec app pacetion reset-password someone@example.com
```

A deleted workspace keeps its URL and its data for 90 days. After that, a daily job deletes it for good.

## Develop

You need Go 1.27, Node 22.12 or newer, Docker and `make`.

| Command | What it does |
|---|---|
| `make setup` | Installs the npm packages |
| `make check` | Runs all checks and tests except the browser test. It starts a PostgreSQL container for tests on port 55632 |
| `make e2e` | Builds the image, starts it with empty volumes and walks through the first run, invites and settings in a browser |
| `make generate` | Updates the SQL code, `openapi.yaml` and the TypeScript types. Run it after changing queries or API operations |

For live reload, start the server with `PACETION_BASE_URL=http://localhost:5173` and run `npm run dev` in `web/`.

### Where things are

| Path | Content |
|---|---|
| `cmd/pacetion` | Commands, and the wiring between modules |
| `internal/platform` | What all modules share: database access, permissions, events, HTTP, email |
| `internal/identity`, `internal/workspace` | One directory per module. Modules do not import each other |
| `internal/readmodel` | Read-only queries that join the tables of several modules |
| `migrations` | Database schema. Tables without a workspace policy are listed in `global_tables.txt` |
| `web` | React app |
| `ee` | Paid features |

## License

Everything outside `ee/` is licensed under the [GNU AGPL 3.0](LICENSE). Files in `ee/` have a [commercial license](ee/LICENSE). The image contains both.
