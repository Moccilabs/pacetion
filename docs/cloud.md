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

## Plans and payments

Without a file with plans, nothing has a limit, nobody pays, and there is no **Billing** page and no audit log. Pacetion writes a warning about that to the log at every start.

> [!IMPORTANT]
> This release has no real payment provider yet, only the interface for one (`ee/billing`). Until then, a file can only have plans that cost nothing: with a price in it, Pacetion does not start.

### The file with the plans

Copy [`cloud-plans.example.yaml`](cloud-plans.example.yaml) and make it your own. Its names, prices and limits are an example and not final. Exactly one plan is free, and every workspace begins with it.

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

`compose.yaml` does not pass these variables on. Put them into a `compose.override.yaml` next to it:

```yaml
x-billing: &billing
  environment:
    PACETION_CLOUD_PLANS_FILE: /etc/pacetion/plans.yaml
  volumes:
    - ./plans.yaml:/etc/pacetion/plans.yaml:ro

services:
  app: *billing
  worker: *billing
```

| Variable | Used by | Meaning |
|---|---|---|
| `PACETION_CLOUD_PLANS_FILE` | app, worker | The file with the plans. Only for cloud mode |
| `PACETION_BILLING_PROVIDER` | app, worker | The payment provider. Needed as soon as a plan has a price |
| `PACETION_BILLING_SECRET_KEY` | app, worker | For questions to the API of the provider |
| `PACETION_BILLING_WEBHOOK_SECRET` | app, worker | Checks that a report comes from the provider. It sends them to `https://<your address>/api/v1/billing/reports` |
| `PACETION_BILLING_API_URL` | app, worker | Optional: another address of the API |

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

Outgoing https to the host in the publishable key, for the keys that prove sign-ins, to `api.clerk.com`, and to the payment provider, if there is one. Browsers load the form from the first host. The Content-Security-Policy allows this, `img.clerk.com` for pictures in the form, and `challenges.cloudflare.com` for the check against robots.

## How it behaves

**Signing up and in.** An account belongs to the ID that Clerk gave a person, never to an address. If somebody signs up with an address that another account has, they are told so, and nothing is connected.

**Signing out.** Pacetion ends its session, and then the one at Clerk. The next person on this browser has to sign in. When Pacetion ends a session, a proof of the old session at Clerk does not open a new one. If the session of Pacetion had already ended by itself, the sign-in page ends the one at Clerk before it lets anybody in.

**When Clerk is down.** Nobody can sign in or sign up, and is told to try again. People who are signed in notice nothing. Pacetion keeps the keys of Clerk for a day, so shorter outages of only the key server go unnoticed, too.

**Name and address.** The name is copied once, at sign-up, and people change it in Pacetion. A new verified primary address at Clerk also becomes the address in Pacetion.

### Deleted and banned people

When somebody deletes their account at Clerk, or you ban them there, Clerk reports it. Pacetion ends all their sessions and closes the account. Their work, comments and memberships stay, with their name. After a deletion the address is removed, and whoever signs up with it is a new person. Taking back a ban opens the account again.

If a report gets lost, a check of all accounts finds the difference. It runs once a day, and at a start if there was none on that day (UTC) yet. It closes nothing when the secret key belongs to another application, because everybody would then seem to be deleted.

A closed account keeps its role. If it was the only owner of a workspace, nobody can change what only owners can, until you give the workspace another owner.
