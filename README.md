# Pacetion

Project management for software teams, on your own server. One binary contains the web app, the API and the background worker. It needs PostgreSQL, and a small service in the same image with which people [write pages and descriptions together](#pages).

Pacetion is at an early stage. Today you can install it, create the first account, create workspaces, invite people, manage their roles, create projects with their own statuses, share them with guests, manage labels, track work items in a list and on a board that update while others work, find them by words or codes from everywhere, attach files to them, write pages together at the same time, find out in an inbox or by email what others did, choose what to hear about, be reminded of what is due, see on the home page what is yours in all projects, see how far a project is, plan work in cycles with a burndown, complete them and move what is left, edit work items in a table and save or share its filters and columns as views, restore what was archived, import work items from a CSV file, export a project or the whole workspace, change the settings of workspaces and accounts, back up and restore the installation, and upgrade it safely.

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

### Back up

Run this in the folder with `compose.yaml`. Pacetion keeps working in the meantime.

```sh
docker compose run --rm backup backup
```

It writes one file such as `pacetion-20261225-030000Z.tar.gz` to `backups/`, or to the folder in `PACETION_BACKUP_DIR`. The file has the database, the local files and the schema version. It gets its name only when it is complete and verified.

Copy the file to another server or disk, and keep it private: it is not encrypted, and it contains personal data and password hashes.

**Not in the backup:**

- `PACETION_SECRET_KEY`. Keep a copy of it in another safe place, such as a password manager. Without this key, stored credentials in the backup cannot be read, and [GitHub](#github) and [Slack](#slack) have to be connected again.
- The rest of `.env`, and your reverse proxy with its certificates.
- Exports of workspaces. After a restore on another server, make them again.
- Files in [S3](#files), if you use it. The command says how many there are. Back up the bucket at its provider, for example with versioning.

**Every day:** set `COMPOSE_PROFILES=backup` in `.env` and run `docker compose up -d`. This makes a backup every 24 hours, named `pacetion-daily-…`, and keeps the last 7. It never deletes other files in the folder. After a failure it keeps the old backups and tries again after five minutes. `docker compose logs backup` shows the result.

### Upgrade

Pacetion makes a backup of the database before it changes the schema, and puts everything back if that fails. Run these steps in the folder with `compose.yaml`.

1. Keep the version you have, so that you can go back to it:

   ```sh
   docker tag pacetion:local pacetion:previous
   ```

2. Get the new version. Pacetion keeps working in the meantime.

   ```sh
   git pull
   docker compose build
   ```

   On a server without internet, load the new image and copy the new `compose.yaml` instead, as in [Restore on another server](#restore-on-another-server).

3. Update the database:

   ```sh
   docker compose run --rm migrate
   ```

   If the new version changes the schema, this disconnects Pacetion, writes a file such as `pacetion-before-upgrade-20261225-030000Z.tar.gz` to `backups/`, and then makes the changes. People see errors until it is done. The newest 3 of these files are kept. They have only the database, because an upgrade does not touch local files.

4. If step 3 succeeded, start the new version:

   ```sh
   docker compose up -d --wait
   ```

**If step 3 fails,** the database is as it was before, and the version you have works again by itself. The message names the migration that failed and the backup. Until there is a corrected version, make the old one the current one again, so that a later `docker compose up` does not start the new one:

```sh
docker tag pacetion:previous pacetion:local
```

| Message | What to do |
|---|---|
| Not enough disk space, or the disk is full | Free some space, or set `PACETION_BACKUP_DIR` in `.env` to a folder on another disk. Then repeat step 3 |
| Pacetion is running or still connected | `docker compose stop app`, then repeat step 3 |
| An earlier upgrade was interrupted | Nothing if it succeeds now. Otherwise solve the problem and repeat step 3 with the new version, or go back with the backup that the message names |
| The database could not be put back | Repeat step 3, or go back with the backup that the message names |

**If the server loses power or step 3 is killed,** Pacetion cannot connect to the database until you repeat step 3. It continues safely from where it stopped.

**If you skip step 3,** `docker compose up -d` updates the database too, but Docker removes the old container first. After a failure nothing runs, although the database is as it was. Start the old version again:

```sh
docker tag pacetion:previous pacetion:local
docker compose up -d --wait
```

With your own PostgreSQL, use a database that has only Pacetion in it, and let the owner role see and disconnect the app: `GRANT pg_read_all_stats, pg_signal_backend TO` the owner. Without both rights, stop the app before step 3.

### Go back to the old version

After an upgrade that succeeded, you can still return to the version and the data from before it. **Everything that people entered since the upgrade is lost.** Local files stay.

```sh
docker compose stop app
docker tag pacetion:previous pacetion:local
docker compose run --rm backup restore -replace pacetion-before-upgrade-20261225-030000Z.tar.gz
docker compose up -d --wait
```

Use the file that step 3 of the upgrade named. If it named none, the schema did not change: leave out the line with `restore`. Such a file only fits the installation it was made of. To move to another server, use a file from [Back up](#back-up).

### Restore on another server

A backup can only be restored into an empty installation, by the same or a newer version of Pacetion. With `-replace`, it replaces what an installation has now: its data and, unless the backup has only the database, its local files. Only restore files that you trust: a backup contains database commands.

1. On the new server, get the code and create `.env` as in step 1 of [Install](#install). Set `PACETION_SECRET_KEY` to the key of the old installation. The other secrets can be new.

   A server without internet does not need the code. Copy `compose.yaml`, `.env` and the two images instead. On the old server:

   ```sh
   docker save pacetion:local postgres:18.7-alpine | gzip > images.tar.gz
   ```

   On the new server:

   ```sh
   docker load -i images.tar.gz && mkdir -p backups
   ```

2. Copy the backup to `backups/` and restore it. The first run may build the image.

   ```sh
   docker compose run --rm backup restore pacetion-20261225-030000Z.tar.gz
   ```

3. Start Pacetion and sign in as before:

   ```sh
   docker compose up -d --wait
   ```

If the restore is refused or fails, it says why and leaves the installation as it was. If it cannot put the database back after a failure, it says that too.

| Message | What to do |
|---|---|
| Pacetion is running | `docker compose stop app`, then try again |
| Already contains data or files | Use a new server, or another folder and `COMPOSE_PROJECT_NAME`. To give up what is there now, add `-replace` |
| Has only the database | The file is from before an upgrade. Use one from [Back up](#back-up) |
| Damaged | Use another copy of the file |
| The backup is newer | Install at least the version that the message names |
| `PACETION_SECRET_KEY` is not the key | Set the old key. If it is lost, add `-accept-other-key` after the file name: people can sign in, but stored credentials, such as those for [GitHub](#github) and [Slack](#slack), have to be entered again, and open invites, join links and reset links end |

**If the server loses power, the restore is killed, or it cannot put the database back:**

- With `-replace`, run the same command again. Never delete the volumes: they have the local files, and a file from before an upgrade only fits the database that is there.
- Without `-replace`, the installation was empty before. Start again with empty volumes.

With your own PostgreSQL instead of the one in `compose.yaml`, the owner role needs `BYPASSRLS` to read all workspaces, the server needs the extension `btree_gin` that comes with PostgreSQL (some systems put it into a package named `postgresql-contrib`), the owner role needs the privilege `CREATE` on the database to add it (`GRANT CREATE ON DATABASE <database> TO <owner role>;`, which the owner of the database has already), and the limited role needs the same name on both servers.

### HTTPS

Put a reverse proxy with a certificate in front of the port, such as Caddy, nginx or Traefik, and set `PACETION_BASE_URL` to the `https://` address. Without HTTPS, passwords travel unencrypted. Use plain `http://` only to try Pacetion on your own machine.

Open pages keep one connection to `/api/v1/workspaces/…/events` to learn of changes. It sends something every 25 seconds. The proxy must pass that on at once and must not end the connection earlier. Caddy, nginx and Traefik do so with their defaults.

### Pages

Several people can write a page or the description of a work item at the same time. The service `collab` joins what they type. It is in the same image, `docker compose up` starts it, and it needs no internet and no configuration.

- Without it, pages and descriptions can be read but not written, and everything else works. New work items can still begin with a description. `docker compose logs collab` says why it does not run.
- A description from an older version is prepared for this when somebody opens it for the first time, and says the same afterwards. If that is not possible, it can only be read, and the log of `collab` has its ID.
- What the page calls "Saved" is in the database, and so in every backup. What somebody types without a connection stays in their browser until it is back.
- The app and `collab` know each other by `PACETION_INTERNAL_SECRET`. If it is empty, `migrate` makes one and keeps it in a volume of its own. The app answers `collab` on port 8090: never publish that port.
- Run one `collab` only. Two of them would not know of each other's changes.
- After a restore with `-replace`, a page or a work item that is still open in a browser can bring its newer text back. Ask people to close them first.

Browsers reach it through the app, with a WebSocket at `/api/v1/collaboration`. Caddy and Traefik pass that on with their defaults. nginx needs `proxy_http_version 1.1`, `proxy_set_header Upgrade $http_upgrade` and `proxy_set_header Connection "upgrade"` for this address.

### Email

Set `PACETION_SMTP_URL` and `PACETION_MAIL_FROM` to send invites, links for new passwords and unread notifications by email. Without them, whoever invites someone gets a link to pass on, and you make reset links with a [command](#commands).

A notification that stays unread for 5 minutes goes out by email, together with everything else that is unread by then. Each member chooses under **Settings > Notifications** which ones that are, and can stop them with a link in every email, without signing in. When the mail server does not answer, Pacetion tries again for a day. The emails load nothing from the internet and do not report whether somebody opened them.

The connection to the mail server is always encrypted: `smtp://` uses STARTTLS and fails if the server does not offer it, `smtps://` uses TLS from the start. Sign-in uses the user name and password from the URL. Write special characters in them percent-encoded, for example `%40` for `@`.

### Files

People attach files of up to 50 MB to work items and comments. `PACETION_MAX_FILE_MB` changes the limit. A reverse proxy can have a lower one: nginx refuses more than 1 MB unless you set `client_max_body_size`, for example to `50m`, and should pass uploads on at once with `proxy_request_buffering off`.

The files are in `PACETION_DATA_DIR` on your server and in every [backup](#back-up). A file that is deleted disappears for people at once, and from the disk soon after. What an interrupted upload leaves is gone within a day.

To keep them in S3 instead, set the `PACETION_S3_…` variables in `.env` and run `docker compose up -d`. Any server that speaks the S3 protocol works. Files from before stay on the disk and keep working. All files still go through Pacetion, which checks for every download whether the person may see it, so the bucket has to stay private.

- Create the bucket first, for this installation alone: once a day, Pacetion deletes what it finds in the folder `files/` and does not know.
- The key needs `s3:GetObject`, `s3:PutObject`, `s3:DeleteObject` and `s3:AbortMultipartUpload` for the objects, and `s3:ListBucket` and `s3:ListBucketMultipartUploads` for the bucket.
- If the bucket cannot be reached, files cannot be opened or uploaded, and everything else works. The log says at the start whether the bucket can be used.
- Do not remove the variables again while files are in the bucket: nobody could open those files any more.

### GitHub

A workspace can show the pull requests of its repositories on work items, and a merge can complete them. Each workspace uses its own GitHub App, which you create, so no data passes through anybody else. GitHub has to reach `PACETION_BASE_URL` from the internet, and Pacetion has to reach `api.github.com`. GitHub Enterprise Server is not supported. Until somebody connects GitHub, Pacetion sends nothing there.

1. As an owner or admin of the workspace, open **Settings > Integrations** and select **Connect**. Keep this page open: it has the two addresses for the next step.
2. On GitHub, open the settings of your organization, or of your account, and select **Developer settings > GitHub Apps > New GitHub App**.
   - **GitHub App name** and **Homepage URL**: what you like, for example the address of Pacetion.
   - **Setup URL**: paste the one from Pacetion, and turn on **Redirect on update**.
   - **Webhook**: leave it active, and paste the webhook URL from Pacetion. Think of a long random secret, for example with `openssl rand -hex 32`, and enter it.
   - **Repository permissions**: set **Pull requests** to **Read-only**. **Metadata** gets the same by itself. Pacetion needs nothing else.
   - **Subscribe to events**: turn on **Pull request**.
   - Let it be installed **only on this account**.
3. Create the app. Its page shows the **App ID**. Further down, select **Generate a private key**, which downloads a `.pem` file.
4. In Pacetion, enter the App ID, the webhook secret and the content of the `.pem` file, and select **Save and install**. GitHub then asks which repositories to share, and sends you back.
5. Choose the project of each repository. Its pull requests can name only the work items of this project.

A pull request appears on every work item whose code, such as `WEB-41`, is in its title, its text or the name of its branch. With `Fixes WEB-41`, `Closes WEB-41` or `Resolves WEB-41` in its title or text, merging it into the main branch also completes the work item. Under **Status changes** you decide what else happens when it is opened or closed. A work item that is done stays done. Pull requests from before you connected GitHub appear with their next change.

**Webhook deliveries** shows for 30 days what GitHub has sent and what became of it. After a failure, select **Process again**.

Pacetion encrypts the private key and the webhook secret with a key that it makes from `PACETION_SECRET_KEY`, and never shows them again. That key is not in the database and not in a [backup](#back-up), so keep a copy of it. If it is lost or changed, everything else works, and the page of GitHub asks you to connect again: enter the webhook secret and the private key, or new ones, and links and projects stay.

When you disconnect GitHub, Pacetion deletes both secrets and refuses further webhooks. Pull requests that are linked already stay on their work items. The app itself remains on GitHub until you delete it there.

### Slack

People can get their notifications as direct messages in Slack, besides the inbox. Each workspace uses its own Slack app, which you create, so no data passes through anybody else. Pacetion has to reach `slack.com`. Slack does not have to reach Pacetion. Until somebody connects Slack, Pacetion sends nothing there.

1. Open [api.slack.com/apps](https://api.slack.com/apps), select **Create New App > From scratch**, and choose a name, such as Pacetion, and your Slack workspace. Messages come from this name.
2. Under **OAuth & Permissions > Scopes > Bot Token Scopes**, add these four. Pacetion needs nothing else.
   - `chat:write` sends the messages.
   - `im:write` opens the conversation with a person.
   - `users:read` and `users:read.email` find people by their email address.
3. On the same page, select **Install to Workspace**. An admin of Slack may have to allow it. Then copy the **Bot User OAuth Token**, which starts with `xoxb-`.
4. In Pacetion, as an owner or admin of the workspace, open **Settings > Integrations**, select **Connect** at Slack, and paste the token. Pacetion checks it and its permissions before it saves it.
5. Select **Send a test message**, and look into your direct messages in Slack.

Under **People** you see who is in Slack with the same email address as in Pacetion. Everyone else gets nothing in Slack. New members are looked up at once, and everyone again once a day. If somebody has just joined Slack or changed their address there, select **Match again** instead of waiting.

Under **Settings > Notifications**, each person chooses what arrives in Slack. Until they do, these are mentions and new assignments. A message says who did what, and has the code and the title of the work item with a link. It has nothing of a description or a comment, but the title of a private project's work item is then in Slack, too. Pacetion checks right before it sends whether the person may still see the work item.

While Slack is down, Pacetion tries for up to a day. When Slack does not say whether a message has arrived, Pacetion does not send it again, so a message can be lost, but does not come twice. The inbox has everything in any case.

Pacetion encrypts the token with a key that it makes from `PACETION_SECRET_KEY`, and never shows it again. If the token is revoked or the key is lost, the page of Slack asks for a new token. What happened in the meantime is not sent later. When you disconnect Slack, Pacetion deletes the token and the matches. The app itself remains in Slack until you delete it there.

### License

Everything that this file describes is free, for any number of users. Paid features need a license key. The admin of the installation pastes it under **Settings > License**. Pacetion checks it on your server, without internet, and needs no restart.

Admins of the installation see a reminder 30 days before a license ends, and get one email if the installation sends email. After the end, paid features that are set up keep running, but their settings are locked. Your data stays and can be exported.

### Audit log

With a license, owners and admins of a workspace see under **Settings > Audit log** who changed members, access to projects, settings and security, and when. They can filter it and export it as a CSV file. It starts to record with the first license and goes on after its end. Nobody can change an entry, and there is no limit for how long they are kept: only the final deletion of a workspace takes them along. Entries about the installation, such as a new license, are in the log of every workspace.

Whoever has the password of the database owner can still change everything in the database. Export the log regularly if you have to prove that nobody did.

### Sign in with SSO

With a license, people can sign in with the company account that they already have, through an identity provider that supports SAML 2.0. This needs [HTTPS](#https).

When you turn off somebody's account there, they can no longer sign in here with SSO. They can still use a password, or set one by email, until you turn on **Require SSO**. Admins of the installation and some owners can do so even then, as described below.

1. Open **Settings > SAML** as an admin of the installation, and give the two addresses there to the identity provider.
2. Let it send a persistent NameID, which never changes for a person, and an attribute `email`. It has to sign the assertion with RSA and SHA-256 or better, and must not encrypt it.
3. Paste the address of its metadata, or the XML. Choose how long people stay signed in, and select **Save and test**.
4. After the test has passed, turn it on.

**Require SSO** ends the use of passwords. Only admins of the installation, and owners of workspaces that exist when you turn this on, can still sign in with their password, for example when the identity provider is down. So before you turn it on:

- Check who owns each workspace. Everyone can create one.
- Owners and admins who joined with SSO have no password yet. They should set one under **Settings > Security**.

Somebody new needs an invite to a workspace the first time. Somebody with an account enters its password once to connect the two. Sessions that are open when an account is turned off end after the time that you have chosen, at most 12 hours. To end all sessions of a person at once, make a link with `pacetion reset-password` and use it.

If the identity provider is in your own network, set `PACETION_ALLOWED_PRIVATE_ADDRESSES` or paste the XML. Pacetion loads the metadata again every day, so it learns of new certificates by itself. With pasted XML, you have to do that.

After a change to another identity provider or another attribute for the ID of a person, everyone connects their account again with their password. Whoever has none sets one with **Forgot password?** first.

### Public demo

An installation in demo mode gives every visitor a workspace of their own with examples, without an account. After 24 hours it is deleted with everything in it. Nobody can sign up, sign in, invite people, upload files, import, export the workspace, or get email.

Use a separate installation with its own database for this, never one that people work in. Pacetion refuses to start in demo mode when the database already has accounts.

1. Follow [Install](#install) up to the first step on a new server or in another folder, and give the installation its own `PACETION_PORT`. Two on the same server also need their own project name: add `COMPOSE_PROJECT_NAME=pacetion-demo` to `.env`.
2. Set up the reverse proxy as in [HTTPS](#https). It has to add the address of the visitor to the header `X-Forwarded-For`, which Caddy does by itself. In nginx, use `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;`.
3. Change `.env`. Leave the settings for email empty.

   ```sh
   PACETION_PORT=127.0.0.1:8090
   PACETION_DEMO=true
   PACETION_TRUSTED_PROXIES=172.16.0.0/12
   ```

   `PACETION_TRUSTED_PROXIES` has the address from which the proxy reaches Pacetion. For one on the same server that is the network of Docker, as above. This is safe only while nobody can reach the port without the proxy, so keep the `127.0.0.1` in front of it. Without this setting, all visitors behind the proxy count as one address. The server log then has a warning with the address to enter.

4. Start it with `docker compose up -d --wait`, and open the address. There is no setup token: the first page offers the demo.

**Limits:** one address can open 10 demos within an hour, and there are at most 300 at once. Whoever comes after that is told when to try again. IPv6 addresses of the same /64 network count as one. Change the numbers with `PACETION_DEMO_PER_ADDRESS` and `PACETION_DEMO_MAX_ACTIVE`. Pacetion keeps an address only for this hour, and not in readable form.

The background jobs delete demos one after the other, so visitors do not notice it. If the jobs were down, nobody can open an old demo any more all the same, and it is deleted when they run again. Backups of a demo are not useful, so leave `COMPOSE_PROFILES` empty. To end the mode, delete the installation with `docker compose down --volumes`.

### Configuration

| Variable | Used by | Meaning |
|---|---|---|
| `PACETION_BASE_URL` | app | Public address, for example `https://pacetion.example.com` |
| `PACETION_SECRET_KEY` | app, migrate, backup, restore | Encrypts stored credentials and signs links, at least 32 characters. Back it up separately. Changing it ends all open invites, join links and reset links, and [GitHub](#github) and [Slack](#slack) have to be connected again |
| `PACETION_INTERNAL_SECRET` | migrate, app, collab | Optional: with it the app and `collab` know each other, at least 32 characters. Without it, `migrate` makes one |
| `PACETION_INTERNAL_SECRET_FILE` | migrate, app, collab | Optional, default `/run/pacetion/internal-secret`: where the secret is that `migrate` makes |
| `PACETION_COLLAB_URL` | app | Address of the service for [pages](#pages), in Compose `http://collab:8081`. Without it, pages and descriptions can only be read |
| `PACETION_INTERNAL_LISTEN_ADDR` | app | Optional, default `:8090`: where the app answers `collab`, and nobody else. With `PACETION_METRICS`, whoever collects the numbers, too |
| `PACETION_METRICS` | app | Optional, default `false`: `true` adds `/metrics` for Prometheus at `PACETION_INTERNAL_LISTEN_ADDR`. Not passed on by `compose.yaml`. The [cloud](docs/cloud.md#metrics-and-alarms) has it on |
| `PACETION_APP_INTERNAL_URL` | collab | Optional, default `http://app:8090` |
| `PACETION_COLLAB_LISTEN_ADDR` | collab | Optional, default `:8081` |
| `PACETION_DATABASE_URL` | app, migrate, restore | PostgreSQL URL of the limited role. `migrate` and `restore` create this role |
| `PACETION_OWNER_DATABASE_URL` | migrate, backup, restore | PostgreSQL URL of the role that owns the tables |
| `PACETION_DATA_DIR` | app, worker, backup, restore | Optional, default `/var/lib/pacetion`: local files. With several servers, all of them need the same folder |
| `PACETION_BACKUP_DIR` | migrate, backup | Optional, default `/backups`. In `.env`: the folder on the server, default `./backups` |
| `PACETION_SMTP_URL` | app, worker | Optional mail server, for example `smtp://user:password@smtp.example.com:587` |
| `PACETION_MAIL_FROM` | app, worker | Sender of all email, for example `Pacetion <pacetion@example.com>`. Required with `PACETION_SMTP_URL` |
| `PACETION_MAX_FILE_MB` | app | Optional, default 50: the size of the largest attachment |
| `PACETION_S3_ENDPOINT` | app, worker | Optional: where [files](#files) go instead of `PACETION_DATA_DIR`, for example `https://s3.eu-central-1.amazonaws.com` |
| `PACETION_S3_BUCKET`, `PACETION_S3_ACCESS_KEY`, `PACETION_S3_SECRET_KEY` | app, worker | Required with `PACETION_S3_ENDPOINT` |
| `PACETION_S3_REGION` | app, worker | Optional, default `us-east-1` |
| `PACETION_ALLOWED_PRIVATE_ADDRESSES` | app, worker | Optional: addresses in your own network that Pacetion may load the metadata of an identity provider from, for example `10.0.0.5,192.168.1.0/24` |
| `PACETION_CLERK_PUBLISHABLE_KEY`, `PACETION_CLERK_SECRET_KEY`, `PACETION_CLERK_WEBHOOK_SECRET` | app, worker | Only for offering Pacetion as a service, where [Clerk signs people in](docs/cloud.md). Without them, Pacetion never contacts Clerk |
| `PACETION_CLOUD_PLANS_FILE`, `PACETION_BILLING_…` | app, worker | Only for the cloud, too: [plans and payments](docs/cloud.md#plans-and-payments). An installation of your own has no limits |
| `PACETION_DEMO` | app, worker | Optional, default `false`: `true` makes this installation a [public demo](#public-demo) |
| `PACETION_DEMO_PER_ADDRESS`, `PACETION_DEMO_MAX_ACTIVE` | app | Optional, default 10 and 300: how many demos one address can open within an hour, and how many there are at once |
| `PACETION_TRUSTED_PROXIES` | app | Optional: the addresses of the reverse proxy in front of a public demo, for example `172.16.0.0/12`. Only they are believed when they say who the visitor is |
| `PACETION_LISTEN_ADDR` | app | Optional, default `:8080` |
| `PACETION_LOG_LEVEL` | all | Optional: `debug`, `info`, `warn` or `error` |

Compose builds both database URLs from the passwords in `.env`. Only `migrate`, `backup` and `restore` get the URL of the owner.

### Commands

| Command | What it does |
|---|---|
| `pacetion migrate` | Updates the database schema and the limited role, then exits. Before it changes an existing schema, it makes a backup, and it puts the database back after a failure. `-restore-point` is for the [cloud](docs/cloud.md#upgrade): it marks the moment in the archive of PostgreSQL instead. `-trial-copy` is for a restored copy that you only try out: it makes no backup at all |
| `pacetion serve` | Serves the web app and API, and runs background jobs. `-worker=false` leaves the jobs to `worker` |
| `pacetion worker` | Runs background jobs only |
| `pacetion backup` | Writes one backup. `-every 24h -keep 7` repeats it and keeps the newest files |
| `pacetion restore <file>` | Puts a backup into an empty installation. `-replace` gives up what is in the installation now. `-accept-other-key` continues with another `PACETION_SECRET_KEY` |
| `pacetion reset-password <email>` | Prints a link with which this user can choose a new password. It works once, for 1 hour. Use it when someone forgot their password and the installation sends no email |
| `pacetion license …` | Makes and shows license keys, for whoever sells them. See [ee/README.md](ee/README.md) |
| `pacetion missing-files` | After a restore: lists the uploaded files whose content is not on the disk or in the bucket, without their names. The exit code is 3 if there are any, and 1 if the check itself failed |
| `pacetion cloud stats` | Counts who pays and who stays, in [cloud mode](docs/cloud.md#numbers) |
| `pacetion restore-workspace <slug>` | Brings back a workspace that its owner deleted in the last 90 days, with its members. The slug is the workspace's part of the URL |
| `pacetion active-members` | Prints how many members were active last week, for each workspace and in total. `-week 2026-12-14` takes the week with this day. Someone is active who created, changed or commented on a work item. Guests are left out |
| `pacetion unread-notifications` | Prints how many notifications in the inbox, reminders included, were still unread after 7 days, for each workspace and in total. It counts what came between 180 and 7 days ago, without those that somebody only gets by email, and without what nobody can open: notifications of archived projects, and of projects that the member may not see any more |

With Compose, run them in the container of the app:

```sh
docker compose exec app pacetion reset-password someone@example.com
```

A deleted workspace keeps its URL and its data for 90 days. After that, a daily job deletes it for good.

The same goes for archived projects, work items and pages. A page takes the pages below it along. The page **Archive** shows them with the days that are left, and brings them back. Permanent deletion takes their comments and history along, so the burndown of a cycle that is not completed no longer counts them. A completed cycle keeps its numbers. The identifier of a deleted project and the codes of deleted work items are never used again. The history of a week that is more than 90 days ago can therefore have gaps, and `active-members` can count too few for it.

A notification that somebody has read, or that they only get by email, is deleted after 180 days.

## Take your data out

An owner can export the whole workspace under **Settings > Import & export**. The ZIP file has CSV for spreadsheets, JSON for programs, and every page that is not archived as Markdown and JSON, with its images, and its `README.txt` explains both. It contains everything at one moment: also private projects, archived work items, comments, files, the notifications of each person and what they chose about them, and the email addresses of members, but no passwords, sessions or invite links. If the installation has an audit log, its entries are in the file too. The file is deleted from the server after 7 days. While it is there, it takes up space in `PACETION_DATA_DIR`.

Everyone who sees a project can export its work items as a CSV file, which can be imported again. An import takes at most 10,000 rows and 10 MB per file, so split a larger one first. A label name that is used in both groups comes back as the Area label, unless the work item has both. A cycle is found by its name among those of the project that are not completed. If there is none, the preview says so, and the work item is imported without a cycle. An export of a workspace cannot be imported as a whole: to move an installation, use a [backup](#back-up).

## Develop

You need Go 1.27, Node 22.12 or newer, Docker and `make`.

| Command | What it does |
|---|---|
| `make setup` | Installs the npm packages |
| `make check` | Runs all checks and tests except those of the six commands below. It starts a PostgreSQL container for tests on port 55632 |
| `make e2e` | Builds an image that accepts test licenses, starts it with empty volumes and without internet, and walks through the first run, invites, settings and licenses in a browser. A second installation sells a license to the first one, a third one signs people in with a fake identity provider, a fourth one is a public demo, and a fifth one is in [cloud mode](docs/cloud.md) with a fake Clerk and a fake payment provider. A fake GitHub sends webhooks, and a fake Slack takes messages. Needs `openssl` |
| `make e2e-backup` | Builds the image, backs up an installation while it is written to, and restores it. Also runs the Go tests that need `pg_dump` |
| `make e2e-upgrade` | Upgrades from an old version, with a migration that fails and without, and goes back. Runs the commands from this file |
| `make e2e-recovery` | Kills PostgreSQL of the [cloud](docs/cloud.md) while people write, restores it from a second provider, and prints what was lost and how long it took. Also an upgrade that fails there, and the metrics with their alarms. Takes about 20 minutes |
| `make e2e-storage` | Attaches files in a browser with files on the disk and in S3, fills the disk, and backs up and restores. Also runs the Go tests that need S3 |
| `make load` | Measures how fast 50 people can read 100,000 work items. See [Load test](#load-test) |
| `make generate` | Updates the SQL code, `openapi.yaml`, `ee/openapi.yaml` and the TypeScript types. Run it after changing queries or API operations |

For live reload, start the server with `PACETION_BASE_URL=http://localhost:5173` and run `npm run dev` in `web/`.

### Load test

`make load` builds the image and starts it with empty volumes on port 18492. The app and PostgreSQL share the first two cores and have 1 GB and 2.5 GB of memory, next to 512 MB for `collab`. It fills the database with 100,000 work items in 20 projects, with comments and history, which takes about two minutes. Then 50 people read for one minute: each opens a page with the requests that the web app sends for it, waits about a second, and opens the next one.

It prints the p95 of each kind of read and of all together, and deletes the volumes. The exit code is 1 if a p95 is above 500 ms, a request failed or the search reads a table without its index. The result only means something on a machine with at least 4 cores that does nothing else, so note the load average that it prints. It does not run in CI. `LOAD_PROJECT`, `LOAD_IMAGE` and `LOAD_PORT` change the names and the port, and `e2e/load.sh -people 20 -duration 5m` changes the load.

### Where things are

| Path | Content |
|---|---|
| `cmd/pacetion` | Commands, and the wiring between modules |
| `cmd/loadtest` | The people of the [load test](#load-test) |
| `cmd/fake-github`, `cmd/fake-slack` | Act as GitHub and Slack in `make e2e` |
| `internal/platform` | What all modules share: database access, permissions, events, signals to open pages (`live`), reports from other services (`webhook`), uploaded files (`storage`), limits of plans (`quota`), HTTP, email, numbers for alarms (`metrics`), requests to other servers (`outbound`), encryption of stored credentials (`secret`) |
| `internal/identity`, `internal/workspace` | One directory per module. Modules do not import each other |
| `internal/identity/clerk` | [Cloud mode](docs/cloud.md): proofs and reports of Clerk, what is turned off. `cmd/fake-clerk` takes the place of Clerk in the tests |
| `deploy/cloud` | What runs the [cloud](docs/cloud.md): Compose file, backup, restore, upgrade, example alarms |
| `internal/integration` | Import, export and connections with other services: `connection` keeps them and their secrets, `github` and `slack` use it |
| `internal/demo` | The [public demo](#public-demo): examples, limits, what is turned off, deletion |
| `internal/entitlement` | Answers whether a paid feature is allowed. Without the code in `ee`, the answer is always no |
| `ee/cloud` | [Plans and payments](docs/cloud.md#plans-and-payments) of the cloud. `ee/billing/fake-payments` acts as the payment provider in `make e2e` |
| `internal/readmodel` | Read-only queries that join the tables of several modules |
| `migrations` | Database schema. Tables without a workspace policy are listed in `global_tables.txt` |
| `packages/editor-schema` | The blocks that a formatted text can have, for the server, `collab` and the web app |
| `collab` | The service that joins what people type into a [page or a description](#pages). It has no access to the database |
| `web` | React app |
| `ee`, `web/src/ee` | [Paid features](ee/README.md). The core never imports them, except in `cmd/pacetion/ee.go` and `web/src/paid.ts` |

## License

Everything outside `ee/` and `web/src/ee/` is licensed under the [GNU AGPL 3.0](LICENSE). Files in those two directories have a [commercial license](ee/LICENSE). The image contains both.
