# Cloud mode

In cloud mode, anybody can sign up and create a workspace, and [Clerk](https://clerk.com) proves who they are. Pacetion then makes the same session as on any other installation. Workspaces, members and roles are only in the database of Pacetion.

This is for whoever offers Pacetion as a service. An installation for your own team needs none of it: without the variables below, Pacetion never contacts Clerk, and browsers load nothing of it.

## What is different

- There is no setup page and no admin of the installation. Everybody signs up, creates a workspace and owns that.
- Nobody has a password in Pacetion. The pages and operations for the setup, passwords and reset links answer 404, and `pacetion reset-password` refuses to run.
- Licenses, the features that need one (SAML and the audit log) and the public demo do not exist here. Pacetion refuses to start when cloud mode and `PACETION_DEMO` are both on, or when the database has a license.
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

Follow [Install](../README.md#install) with a new database, and add this to `.env` before the first start:

```sh
PACETION_BASE_URL=https://app.example.com
PACETION_CLERK_PUBLISHABLE_KEY=pk_live_…
PACETION_CLERK_SECRET_KEY=sk_live_…
PACETION_CLERK_WEBHOOK_SECRET=whsec_…
```

All three are needed. If one is missing, Pacetion does not start and says which. `PACETION_BASE_URL` has to be exactly the address in the browser: Pacetion refuses proofs that Clerk made for another one.

Invites and notifications by email need `PACETION_SMTP_URL`, as on every installation. Clerk only sends its own emails, such as codes.

For tests, use the keys of Clerk's development instance (`pk_test_…` and `sk_test_…`). Clerk cannot reach a webhook on your laptop without a tunnel, so a deletion or a ban only arrives with the [daily check](#deleted-and-banned-people).

| Variable | Used by | Meaning |
|---|---|---|
| `PACETION_CLERK_PUBLISHABLE_KEY` | app, worker | Turns cloud mode on, and names the application at Clerk. Browsers see it |
| `PACETION_CLERK_SECRET_KEY` | app, worker | For questions about people to the API of Clerk, and for ending their sessions there |
| `PACETION_CLERK_WEBHOOK_SECRET` | app, worker | Checks that a report comes from Clerk |
| `PACETION_CLERK_API_URL` | app, worker | Optional, default `https://api.clerk.com`. Not passed on by `compose.yaml` |

## What the servers need

Outgoing https to the host in the publishable key, for the keys that prove sign-ins, and to `api.clerk.com`. Browsers load the form from the first host. The Content-Security-Policy allows this, `img.clerk.com` for pictures in the form, and `challenges.cloudflare.com` for the check against robots.

## How it behaves

**Signing up and in.** An account belongs to the ID that Clerk gave a person, never to an address. If somebody signs up with an address that another account has, they are told so, and nothing is connected.

**Signing out.** Pacetion ends its session, and then the one at Clerk. The next person on this browser has to sign in. When Pacetion ends a session, a proof of the old session at Clerk does not open a new one. If the session of Pacetion had already ended by itself, the sign-in page ends the one at Clerk before it lets anybody in.

**When Clerk is down.** Nobody can sign in or sign up, and is told to try again. People who are signed in notice nothing. Pacetion keeps the keys of Clerk for a day, so shorter outages of only the key server go unnoticed, too.

**Name and address.** The name is copied once, at sign-up, and people change it in Pacetion. A new verified primary address at Clerk also becomes the address in Pacetion.

### Deleted and banned people

When somebody deletes their account at Clerk, or you ban them there, Clerk reports it. Pacetion ends all their sessions and closes the account. Their work, comments and memberships stay, with their name. After a deletion the address is removed, and whoever signs up with it is a new person. Taking back a ban opens the account again.

If a report gets lost, a check of all accounts finds the difference. It runs once a day, and at a start if there was none on that day (UTC) yet. It closes nothing when the secret key belongs to another application, because everybody would then seem to be deleted.

A closed account keeps its role. If it was the only owner of a workspace, nobody can change what only owners can, until you give the workspace another owner.
