# Cloud mode

In cloud mode, anybody can sign up and create a workspace, and [Clerk](https://clerk.com) proves who they are. Pacetion then makes the same session as on any other installation. Workspaces, members and roles are only in the database of Pacetion.

This is for whoever offers Pacetion as a service. An installation for your own team needs none of it: without the variables below, Pacetion never contacts Clerk, and browsers load nothing of it.

## What is different

- There is no setup page and no admin of the installation. Everybody signs up, creates a workspace and owns that.
- Nobody has a password in Pacetion. The pages and operations for the setup, passwords and reset links answer 404, and `pacetion reset-password` refuses to run.
- Licenses, SAML and the public demo do not exist here. Paid features belong to the [plan of a workspace](#plans-and-payments) instead of a license. Pacetion refuses to start when cloud mode and `PACETION_DEMO` are both on, or when the database has a license.
- The database has to be a new one. Pacetion refuses to start with the accounts of another installation, or with those of another application at Clerk. Moving an installation to the cloud is not possible.

## Set up Clerk

1. Create an application at Clerk. For real use, create its production instance, which needs a domain of yours. Pacetion has to be on that domain or on a subdomain, with https.
2. Under **User & authentication**, turn on email addresses, make them required, and have them verified at sign-up. Pacetion only accepts people with a verified primary address, because an invite is for an address.
3. Turn on the ways to sign in that you want, such as passwords, codes by email, or Google. Leave organizations off: Pacetion does not use them.
4. Decide whether people can delete their account at Clerk. If they do, [Pacetion follows](#deleted-and-banned-people).
5. Under **API keys**, copy the publishable key and the secret key.
6. Under **Webhooks**, add the endpoint `https://<your address>/api/v1/auth/clerk/reports` with the events `user.created`, `user.updated` and `user.deleted`. Copy its signing secret.

Clerk shows its name below the form. Removing it is an option of its paid plans, and Pacetion does not hide it.

## Set up Pacetion

You need:

- A server with Docker and the Compose plugin. Everything runs on it: the app, the worker, `collab` and PostgreSQL.
- A first bucket for the files that people upload.
- A second bucket, at **another company** than the server and the first bucket. The backup goes there. It is only for this backup, and nobody but you may read it.

Any provider that speaks the S3 protocol works. The keys need to list each bucket, and to read, write and delete in it.

1. Get the code on the server, build the image with a version as its tag, and create the configuration. The loop fills in random secrets.

   ```sh
   git clone https://github.com/Moccilabs/pacetion.git && cd pacetion
   docker build -t pacetion:0.1.0 .
   cd deploy/cloud
   cp .env.example .env && chmod 600 .env
   for name in PACETION_SECRET_KEY PACETION_INTERNAL_SECRET PACETION_DB_OWNER_PASSWORD PACETION_DB_APP_PASSWORD PACETION_BACKUP_KEY; do
     sed -i "s/^$name=.*/$name=$(openssl rand -hex 32)/" .env
   done
   ```

2. Fill in the rest of `.env`, which explains every line: the address, the version, the keys of Clerk, the two buckets and the mail server. [Plans](#plans-and-payments) can come later.

   ```sh
   PACETION_BASE_URL=https://app.example.com
   PACETION_CLERK_PUBLISHABLE_KEY=pk_live_…
   PACETION_CLERK_SECRET_KEY=sk_live_…
   PACETION_CLERK_WEBHOOK_SECRET=whsec_…
   ```

3. **Keep a copy of `.env`, and of `plans/plans.yaml` if you have one, outside this server and outside both providers,** for example in a password manager. A restore needs it. Without `PACETION_BACKUP_KEY`, nobody can read the backup.

4. Start it, and check that a base backup arrives. The first one takes a moment.

   ```sh
   docker compose up -d --wait
   docker compose exec backup pacetion-backup list
   ```

5. Put a reverse proxy with a certificate in front of the port, as for [every installation](../README.md#https).

6. Set up the [alarms](#metrics-and-alarms), and do the [drill](#every-month-the-drill) once before the first customer comes.

All three keys of Clerk are needed. If one is missing, Pacetion does not start and says which. `PACETION_BASE_URL` has to be exactly the address in the browser: Pacetion refuses proofs that Clerk made for another one.

Clerk only sends its own emails, such as codes. Pacetion sends invites and notifications, with `PACETION_SMTP_URL`.

For tests, use the keys of Clerk's development instance (`pk_test_…` and `sk_test_…`). Clerk cannot reach a webhook on your laptop without a tunnel, so a deletion or a ban only arrives with the [daily check](#deleted-and-banned-people).

| Variable | Used by | Meaning |
|---|---|---|
| `PACETION_CLERK_PUBLISHABLE_KEY` | app, worker | Turns cloud mode on, and names the application at Clerk. Browsers see it |
| `PACETION_CLERK_SECRET_KEY` | app, worker | For questions about people to the API of Clerk, and for ending their sessions there |
| `PACETION_CLERK_WEBHOOK_SECRET` | app, worker | Checks that a report comes from Clerk |
| `PACETION_CLERK_API_URL` | app, worker | Optional, default `https://api.clerk.com`. Not passed on by the Compose files |

## Plans and payments

Without a file with plans, nothing has a limit, nobody pays, and there is no **Billing** page and no audit log. Pacetion writes a warning about that to the log at every start.

> [!IMPORTANT]
> This release has no real payment provider yet, only the interface for one (`ee/billing`). Until then, a file can only have plans that cost nothing: with a price in it, Pacetion does not start.

### The file with the plans

1. In `deploy/cloud`, copy the example and make it your own. The names, prices and limits in it are not final. Exactly one plan is free, and every workspace begins with it.

   ```sh
   cp ../../docs/cloud-plans.example.yaml plans/plans.yaml
   ```

2. Add `PACETION_CLOUD_PLANS_FILE=/etc/pacetion/plans.yaml` to `.env`. The app and the worker see the folder `plans` there, and cannot change it.
3. Run `docker compose up -d --wait`. After a later change to the file, run `docker compose restart app worker`.

| Field | Meaning |
|---|---|
| `currency` | Of all prices, such as `USD` |
| `id` | Never change it, and never give it to another plan |
| `name`, `description` | What people read |
| `price` | For one seat and one month, in the smallest unit of the currency: `800` is $8.00 |
| `billed` | `monthly` or `yearly`. Only the text on the page: the product at the provider decides what is charged |
| `product` | The ID of the product at the payment provider. A plan with a price needs one |
| `popular` | Marks one plan on the page |
| `trial_days` | How long the first subscription of a workspace is free. Without it, there is no trial |
| `limits` | `seats`, `projects` and `storage` (such as `5 GB`), or `unlimited` for each |
| `features` | `integrations` (GitHub and Slack) and `audit_log` |

Pacetion reads the file at the start. With a mistake in it, it does not start, and names the line. A plan that you remove from the file goes on for the workspaces that have it, as it was, and nobody can choose it any more. The log says how many those are at every start.

| Variable | Used by | Meaning |
|---|---|---|
| `PACETION_CLOUD_PLANS_FILE` | app, worker | The file with the plans. Only for cloud mode |
| `PACETION_BILLING_PROVIDER` | app, worker | The payment provider. Needed as soon as a plan has a price |
| `PACETION_BILLING_SECRET_KEY` | app, worker | For questions to the API of the provider |
| `PACETION_BILLING_WEBHOOK_SECRET` | app, worker | Checks that a report comes from the provider. It sends them to `https://<your address>/api/v1/billing/reports` |
| `PACETION_BILLING_API_URL` | app, worker | Optional: another address of the API. Not passed on by the Compose files |

### What counts

- **Seats** are members who are not guests, and open invites for them. Of several people who come for the last seat at once, one gets it.
- **Projects** are those that are not in the archive.
- **Storage** is the size of all files in the workspace. The pictures of people belong to no workspace. A new logo is never refused.

Limits only stop adding. Nothing that exists is deleted or locked, whatever the plan: people read and change it, and an owner exports the whole workspace. GitHub and Slack connections that exist go on without a plan that has them, but new ones need it. The audit log goes on recording, and can be read and exported. As soon as one plan in the file has the audit log, Pacetion records for every workspace, and the full export contains the entries also when the plan of the workspace does not have it: an owner gets everything that is stored.

### How it behaves

**Paying.** Only owners see **Settings → Billing**. They pay on a page of the provider, which also keeps cards, addresses and invoices. Pacetion stores the brand, the last four digits and the expiry of a card, to show them. The plan changes when the provider confirms the payment, not when people come back. Until then the page says that it waits.

**Seats** are charged by the provider. It hears of the number when somebody subscribes, and once a day after that.

**A payment that failed.** The workspace keeps its plan for 7 days. Its owners get an email, and the page says until when. Without a payment, the workspace is on the free plan after that, and paying brings the plan back.

**The end of a subscription.** The workspace is on the free plan. If it has more than that allows, everything stays, and nothing can be added where it is over a limit.

**Reports.** A report only says that something has changed. Pacetion then asks the provider what is true, so it does not matter whether reports come late, twice or in another order. A daily check asks about every customer, for reports that got lost. When the provider is down, everybody keeps what they have. When it no longer knows a customer or their subscription, the subscription has ended, and the log has a warning.

### Numbers

`docker compose exec app pacetion cloud stats` counts the workspaces on each plan, and for each week of signing up, how many workspaces were still used in their fourth week. The numbers of old weeks can still change, because workspaces, projects and work items that are deleted for good are no longer counted. `-csv` writes the same as a CSV file. It also lists what you should look at: customers of the provider that Pacetion does not know, products that are in no plan, and workspaces with more than one subscription.

## What the servers need

Outgoing https to both providers of buckets, to the host in the publishable key, for the keys that prove sign-ins, to `api.clerk.com`, and to the payment provider, if there is one. Browsers load the form from the first host. The Content-Security-Policy allows this, `img.clerk.com` for pictures in the form, and `challenges.cloudflare.com` for the check against robots.

## How it behaves

**Signing up and in.** An account belongs to the ID that Clerk gave a person, never to an address. If somebody signs up with an address that another account has, they are told so, and nothing is connected.

**Signing out.** Pacetion ends its session, and then the one at Clerk. The next person on this browser has to sign in. When Pacetion ends a session, a proof of the old session at Clerk does not open a new one. If the session of Pacetion had already ended by itself, the sign-in page ends the one at Clerk before it lets anybody in.

**When Clerk is down.** Nobody can sign in or sign up, and is told to try again. People who are signed in notice nothing. Pacetion keeps the keys of Clerk for a day, so shorter outages of only the key server go unnoticed, too.

**Name and address.** The name is copied once, at sign-up, and people change it in Pacetion. A new verified primary address at Clerk also becomes the address in Pacetion.

### Deleted and banned people

When somebody deletes their account at Clerk, or you ban them there, Clerk reports it. Pacetion ends all their sessions and closes the account. Their work, comments and memberships stay, with their name. After a deletion the address is removed, and whoever signs up with it is a new person. Taking back a ban opens the account again.

If a report gets lost, a check of all accounts finds the difference. It runs once a day, and at a start if there was none on that day (UTC) yet. It closes nothing when the secret key belongs to another application, because everybody would then seem to be deleted.

A closed account keeps its role. If it was the only owner of a workspace, nobody can change what only owners can, until you give the workspace another owner.

## The backup

| What | How it gets to the second provider | How far it is behind |
|---|---|---|
| Database | PostgreSQL sends its write-ahead log all the time with [pgBackRest](https://pgbackrest.org). A part goes when it is full, and after 60 seconds in any case | About a minute. The goal is at most 5 |
| Base backup | The service `backup` makes one every day: a full one every week, and what has changed since then on the other days. It also makes one right after a restore | It does not matter: the log since then is there |
| Uploaded files | The service `copy-files` copies new ones every 5 minutes with [rclone](https://rclone.org) | Up to 5 minutes, but the first provider still has them |

- **Everything is encrypted on your server** with `PACETION_BACKUP_KEY` before it is sent, and so are the names of the files. The second provider sees how much there is, and when it changes.
- You can go back to any moment of the last 14 days (`PACETION_BACKUP_KEEP_DAYS`). Files that people have deleted stay in the backup for as long as you can go back, and up to 8 days longer. After you have gone back, the time between that moment and the restore is out of reach.
- **What people are typing into a page** is in the memory of `collab` for a moment. It stores a text one second after the last key, and at least every two seconds while somebody types. What the page does not call "Saved" yet is lost with the server, on top of the minute above. A browser that still has the page open brings its text back when it connects again.
- **Not in the backup:** `.env`, the certificates of your reverse proxy, the file with the plans, and exports of workspaces, which people can make again. An import that was running has to be started again.
- If the second provider cannot be reached, the log stays on the disk of the server and is sent later. Nothing is thrown away, so the disk can fill up after a long time, and then PostgreSQL stops. An [alarm](#metrics-and-alarms) comes long before that.

### What was measured

`make e2e-recovery` runs what is in `deploy/cloud`, kills PostgreSQL while people write, throws its disk away, and restores it on an empty "server". These are its results from 26 December 2026, on one ARM server with 4 cores and 24 GB of memory:

| | Small | Larger | The goal |
|---|---|---|---|
| Database | 393 MB | 2,960 MB | |
| **Lost:** work items that somebody had confirmed as saved | 384 of 6,234: the last **10 seconds** | 400 of 6,282: the last **9 seconds** | 5 minutes |
| **Restored:** from an empty server until Pacetion runs again | **0.5 minutes** | **0.9 minutes** | 4 hours |
| Loading the base backup | 6 seconds | 35 seconds | |
| Adding the log since an older base backup | 404 MB in 10 seconds | 4,029 MB in 157 seconds | |
| Undoing a failed upgrade, including the fresh base backup | 35 seconds | 51 seconds | |
| A single change on a quiet server arrives at the second provider | 54 seconds | 4 seconds | 5 minutes |
| `PacetionArchiveBehind` comes after the second provider went away | 161 seconds | 213 seconds | 5 minutes |

Read them with care:

- **Both "providers" were small S3 servers on the same machine, in its memory.** No network was in between, and no real provider was tested. With one, loading takes as long as the download, so expect more.
- How much is lost is luck: people were writing a lot, so the log went out often. On a quiet server it goes once a minute, so count on about a minute.
- The time does not include renting a server, installing Docker, or changing the DNS name.
- The larger one was measured earlier on that day. Since then a restore starts PostgreSQL once more at its end, which adds some seconds.
- There were only two files. How long many files take was not measured.

**An estimate for 100 GB, which nobody has measured:** between the two sizes, the base backup loaded at about 90 MB per second, and the log was added at about 25 MB per second. At this speed, 100 GB take about 20 minutes, and 10 GB of log since the last base backup another 7. With a real provider, the network decides: the 4 hours need about 8 MB per second from the second provider to the server. The [drill](#every-month-the-drill) tells you your own numbers.

## Metrics and alarms

The app answers at `/metrics` on port 8090, in the format of Prometheus. The Compose file does not publish this port. **Never publish it, and never point your reverse proxy at it.** Run whatever collects the numbers in the network `pacetion-cloud_default`. `deploy/cloud/prometheus.yaml` is an example for that, and `deploy/cloud/alarms.yaml` has the alarms below. Send them to somewhere that does not run on this server, and have something outside check that `https://<your address>/healthz` answers.

| Metric | Meaning |
|---|---|
| `pacetion_http_request_duration_seconds` | How long answers take, for each operation. Downloads of files are left out here and in the next line, because they are as fast as the connection of the visitor |
| `pacetion_http_requests_total` | Answers by status: `2xx` to `5xx` |
| `pacetion_jobs` | Background jobs that are `waiting`, `running`, `scheduled`, `retrying` or `failed`. Failed ones stay for 7 days |
| `pacetion_jobs_oldest_waiting_seconds` | How long the first in the queue has waited |
| `pacetion_wal_archive_lag_seconds` | The age of the oldest change that is not at the second provider: what would be lost now. Up to about 75 is normal. After a crash or a restore, PostgreSQL does not know what has arrived. Then this counts from its start, until the next part arrives |
| `pacetion_wal_archive_waiting_bytes` | How much of the log waits on the disk. After a crash or a restore, first only what is new since then |
| `pacetion_wal_archive_failures_total` | How often sending the log failed |
| `pacetion_wal_archive_enabled` | 0 if PostgreSQL sends nothing |
| `pacetion_backup_last_success_timestamp_seconds` | When the last base backup (`database`) and the last copy of the `files` were complete |
| `pacetion_database_up`, `pacetion_collab_up` | Whether they answer |

There are no names, no IDs and nothing that people wrote in the metrics. The number of time series depends only on how many operations the API has, and stays below 3,000. Counting takes less than a thousandth of a millisecond for each request.

| Alarm | What to do |
|---|---|
| `PacetionArchiveBehind` | `docker compose logs postgres` says why the log cannot be sent. Usually the second provider is down, or the key or the bucket is gone. Everything is sent by itself when it is back |
| `PacetionArchiveOff` | `PACETION_ARCHIVE_MODE` in `.env` has to be `on`. Then `docker compose up -d` |
| `PacetionArchiveFillsTheDisk` | Solve what `PacetionArchiveBehind` says, or make the disk larger. Never delete anything in the folder `pg_wal` |
| `PacetionBaseBackupOld` | `docker compose logs backup`. After you have solved it, `docker compose exec backup pacetion-backup now` |
| `PacetionFilesNotCopied` | `docker compose logs copy-files` |
| `PacetionDown` | `docker compose ps`, then the log of what does not run. If the server is gone: [below](#the-server-is-gone) |
| `PacetionSlow` | Look at which `route` is slow, and whether the server has enough memory and processors |
| `PacetionErrors` | `docker compose logs app` has a line with `"level":"ERROR"` for each |
| `PacetionJobsWait` | `docker compose ps worker`. If it runs, see whether many jobs are `running` |
| `PacetionJobsFail` | `docker compose logs worker` |
| `PacetionCollabDown` | `docker compose logs collab`. People can read pages, but not write them |

## Daily work

Run all commands in `deploy/cloud`.

| | |
|---|---|
| Is everything well? | `docker compose ps` |
| Which backups are there? | `docker compose exec backup pacetion-backup list` |
| Make a base backup now | `docker compose exec backup pacetion-backup now` |
| Copy new files now | `docker compose exec copy-files pacetion-backup copy-files-once` |

### Upgrade

1. Get the new version and build it with its own tag: `git pull && docker build -t pacetion:0.2.0 .` in the main folder. Keep the image of the old version. If the new version changed `deploy/cloud/backup`, also run `docker compose build postgres` in `deploy/cloud`.
2. In `deploy/cloud`, run `./upgrade.sh pacetion:0.2.0`.

The script makes a base backup while people work. Then it stops Pacetion, marks this moment in the log and waits until the second provider has it, changes the database, and starts the new version. People can not work during that last part.

**If a migration fails,** the script brings the database back to the marked moment and starts the old version. Nothing is lost, because nobody could write in between. It ends with an error that names the migration. That needs the second provider, too.

**To go back later,** after an upgrade that worked: set `PACETION_IMAGE` in `.env` to the old version, and use the name of the moment, which is in the output of `upgrade.sh`. **Everything that people entered since the upgrade is lost.**

```sh
./restore.sh --replace --to-name pacetion-before-upgrade-20261226-030000Z
docker compose up -d --wait
```

## When something breaks

### The server is gone

1. Make sure that the old server does not run any more. Two of them would write into the same backup.
2. Take a new server with Docker, and get the same version of the code. Build the image with the same tag, as in [Set up Pacetion](#set-up-pacetion).
3. Put your copy of `.env` into `deploy/cloud`, and the one of `plans.yaml` into `deploy/cloud/plans`.
4. Bring the database back:

   ```sh
   ./restore.sh
   ```

   It says from when the last change is that came back, how long it took, and which files are missing. If the log is long, it says once a minute how far it is.
5. Start Pacetion, let the reverse proxy and the DNS name point to the new server, and check that you can sign in:

   ```sh
   docker compose up -d --wait
   ```

6. Tell your customers which minutes are lost.

### The bucket with the files is gone

Create a new, empty bucket, change the `PACETION_S3_` variables in `.env`, and copy the files back. The database stays as it is.

Files of workspaces that were deleted for good stay away.

```sh
docker compose stop copy-files app worker
docker compose run --rm copy-files restore-files
docker compose up -d --wait
docker compose exec app pacetion missing-files
```

If the server is gone at the same time, `./restore.sh --files` does both. `missing-files` lists what neither provider has, with the ID of the workspace.

### Somebody deleted or destroyed data

`./restore.sh --replace --files --to-time "2026-12-26 10:15:00+00"` brings the whole cloud back to that moment. Without `--files`, attachments that people have deleted since then stay away. **All customers lose what they entered since then,** so it is only for a disaster that hit everybody. For a single customer, restore to the moment before on another server, as in the drill, and look there.

### Messages

| Message | What to do |
|---|---|
| This server has a database already | Nothing was changed. Use an empty server, or add `--replace` to give up what is there |
| The base backup could not be loaded | The lines above it say why. Usually it is the bucket, its key, or another `PACETION_BACKUP_KEY` |
| The log does not reach the moment that you want | It names the last change that there is. Use that moment, or none for the newest state |
| The log stopped too early | The restored state is right, but the archive has later parts. Run the same command again first, with `--replace`: perhaps the second provider did not answer for a moment. Only if it stops at the same change again, a part of the archive was really lost or deleted there. Then start Pacetion with this state |
| PostgreSQL stops again and again | `docker compose logs postgres` says why. Often the disk is full |
| Some files are missing | Did you go back in time? Then run the restore again with `--files`. If the bucket is new or empty: [above](#the-bucket-with-the-files-is-gone). What is missing after that is nowhere any more. Everything else works without it |
| Nobody knows whether files are missing | The check failed, usually because of the first bucket or its key. The database is restored. Solve what the message above it says, and run `docker compose run --rm app missing-files` |
| … of … files are not in the first bucket any more | Many files have disappeared at once, so `copy-files` deletes nothing from the backup. If the bucket is a new one, copy the files back. If people really have deleted them, run `docker compose exec copy-files pacetion-backup tidy-files --all` |
| The bucket for backups cannot be used | If the message above it is about a stanza that does not match, the bucket belongs to another database. Use an empty bucket for a new installation |

## Every month: the drill

A backup counts only after somebody has restored it. Do this on another server, which can be small and only for this day. It needs as much disk as the real one.

- [ ] Get the code and your copy of `.env` and `plans.yaml`, as for a new server. This shows that you can still find them.
- [ ] **Change three lines of `.env` before anything else:** `PACETION_ARCHIVE_MODE=off`, so that this server cannot write into the backup, `PACETION_S3_BUCKET` to an empty bucket for the drill, and `PACETION_SMTP_URL` to nothing.
- [ ] Run `./restore.sh --files`.
- [ ] Note how long it took, and from when the last change is. More than 4 hours or 5 minutes? Then find out why before anything else.
- [ ] Look at the missing files. Only ones from the last minutes may be in the list.
- [ ] Look into the database: `docker compose exec postgres psql -U pacetion_owner pacetion -c "SELECT count(*), max(created_at) FROM events"`. Compare it with the real one.
- [ ] **Do not start Pacetion on this server.** It would send reminders, emails and messages in Slack for a second time.
- [ ] Once more to a moment: `./restore.sh --replace --to-time` with a time from last week.
- [ ] Delete the server, its disk and the bucket for the drill: they have the data of your customers.
- [ ] Write down the date, the size of the database, both numbers, and what did not work as written here.
