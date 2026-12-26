# Paid features

Everything here and in `web/src/ee/` has a [commercial license](LICENSE). The rest of the repository never depends on it: it builds and passes its tests without both directories. Tests check that only `cmd/pacetion/ee.go` and `web/src/paid.ts` know about this code.

| Path | Content |
|---|---|
| `license` | License keys: their format, the check on the server, the reminder and the command that makes them |
| `billing` | The boundary to the payment provider, with a fake one for tests |
| `sales` | The sales mode, which turns a payment into a license key and an email |
| `cloud` | Plans, limits and subscriptions in the [cloud](../docs/cloud.md#plans-and-payments). Its payment provider implements `billing.Subscriptions`, and `billing/fakeprovider` is one for tests |
| `saml` | Sign-in with SAML 2.0. It only proves who somebody is; accounts, sessions and roles stay in `internal/identity`. `samltest` is a fake identity provider for tests |
| `audit` | The [audit log](#audit-log): who changed access, settings and security, and when |
| `openapi.yaml` | The operations that only builds with this code have. `make generate` writes it |

## License keys

**An official image accepts no license key yet.** The list of public keys in `license/keys.go` is empty until the owner of the product makes a pair of keys:

1. On your own computer, in a folder that is not in a repository:

   ```sh
   pacetion license keygen -private-key pacetion-license.pem
   ```

2. Copy the file `pacetion-license.pem` to a second safe place. Without it, no license can be made or extended. Whoever has it can make licenses for everyone.
3. Add the line that the command prints to `officialKeys` in `license/keys.go`, and release a new version.

Then make a key for each customer, and send it to them:

```sh
pacetion license create -private-key pacetion-license.pem -holder "Acme Inc."
```

A license is valid for a year and has all paid features, unless you add `-until 2028-06-30` or `-features audit_log`. It has no limit on users. The command notes every license in `licenses.jsonl` next to the private key. To let one go on, use its ID from that file:

```sh
pacetion license extend -private-key pacetion-license.pem 019b5a3e-0000-7000-8000-000000000000
```

`pacetion license show <key>` prints what a key says.

To replace the pair, add the new public key and keep the old one until the last license that it signed has ended.

## Selling licenses

The sales mode turns a payment into one license key and one email to the buyer. It is meant for one installation, the one of the product owner. Everywhere else it is off: its address answers 404, and no private key is read.

**It cannot be used for real sales yet**, because an official build knows no payment provider. These decisions are open:

| Decision | What it changes |
|---|---|
| The payment provider | A type that implements `billing.Provider`, and its entry in `providers` in `billing/billing.go`. The provider has to report a payment with the name and email address of the buyer and, to extend a license, its ID |
| Product, price and currency | `PACETION_SALES_PRODUCT`, `PACETION_SALES_PRICE` and `PACETION_SALES_CURRENCY` |
| The pair of keys | See [License keys](#license-keys). The sales mode refuses a private key whose public key is not in `license/keys.go` |
| The text of the email | `compose` in `sales/jobs.go` |

### Turn it on

1. Install Pacetion on a server of its own as in the [README](../README.md#install), with a mail server.
2. Copy the private key to that server. Only the user of the container, which has the ID 10001, may read it:

   ```sh
   sudo install -o 10001 -m 600 pacetion-license.pem /etc/pacetion-license.pem
   ```

   Keep it out of the folder of Pacetion and its volumes, so that it never gets into a backup. Whoever controls this server can make licenses, so let nobody else use it.
3. Add a file `compose.override.yaml` next to `compose.yaml`:

   ```yaml
   services:
     app:
       environment:
         PACETION_SALES: "true"
         PACETION_SALES_PROVIDER: "" # its name
         PACETION_SALES_WEBHOOK_SECRET: ${PACETION_SALES_WEBHOOK_SECRET} # from the provider. Put it into .env
         PACETION_SALES_PRIVATE_KEY_FILE: /run/pacetion-license.pem
         PACETION_SALES_PRODUCT: "" # the ID that the product has at the provider
         PACETION_SALES_PRICE: "" # in the smallest unit of the currency: 49900 is 499.00 EUR
         PACETION_SALES_CURRENCY: EUR
       volumes:
         - /etc/pacetion-license.pem:/run/pacetion-license.pem:ro
   ```

4. Run `docker compose up -d --wait`. If something is missing, the app does not start, and `docker compose logs app` says what.
5. At the provider, enter `https://<your address>/api/v1/sales/reports` as the address for reports about payments and refunds.

If `serve -worker=false` and `worker` run as two processes, both need these variables, but only the worker reads the private key.

### What happens with a payment

- A report counts only with a valid signature that is at most 5 minutes old. One payment never leads to a second key, however often it is reported: the primary key of `sales_keys` is the payment.
- The amount, the currency and the product have to be exactly the configured ones. Otherwise there is no key, and the payment is on the list for the owner. If a setting was wrong, correct it, run `docker compose up -d --wait`, and then `pacetion license retry <payment id>`. The same command helps when the server gave up making a key for another reason.
- While the mail server is down, the key is kept, and the email is tried again for about three weeks.
- A payment that names the ID of a license extends it. The new year begins at the old end, or now if that is over. This only works for licenses that were sold here, not for those from `pacetion license create`.
- After a full refund, a license no longer counts as active. The key keeps working at the customer, because installations never ask a server. After a partial refund, the license stays active, and the payment is on the list for the owner.
- If the first year is refunded completely after the buyer has paid for a second one, the license is not shortened: the buyer already has the key for both years. It stays active until the end of the second year, and the refunded payment is on the list for the owner with that date.

```sh
docker compose exec app pacetion license list
docker compose exec -T app pacetion license list -csv > licenses.csv
docker compose exec app pacetion license resend 019b5a3e-0000-7000-8000-000000000000
docker compose exec app pacetion license retry <payment id>
```

`list` counts the active licenses and shows all of them, and below that the payments that you should look at. It does not count licenses that you made with `pacetion license create`, and says so: those are only in `licenses.jsonl`. Backups of this server have the names, the addresses and the license keys of all customers.

## Audit log

The modules publish an event with everything that they change, in the same transaction. `audit` writes the entry in that transaction too, so there is never one without the other. The core only knows that a recorder may exist (`event.Recorder`).

- **A new type of event** needs an entry in the registry of `internal/platform/event`: whether it is audited, which fields it has, and which of them are secret. If it is audited, it also needs a kind in `audit/audit.go`, which gives it a group and a sentence, and the same in `web/src/ee/audit-log-text.ts`. Tests fail until all of this is there. `audit/testdata/sentences.json` has examples that both sides have to answer in the same way.
- A secret field is stored as changed, without its values. The same goes for a field that the registry does not know.
- Recording starts with the first license that has the audit log, and never stops again. Without such a license, nothing is written.
- Names stand in the entry itself, so it can be read after somebody has left.
- The app cannot change or delete an entry: the database refuses it. Only the final deletion of a workspace takes its entries along.
- After 20 failed sign-ins of one person within an hour, the rest of that hour becomes one entry with their number. Refused changes of a password are counted the same way, on their own.

## Paid operations of the API

An operation that needs a license is registered on a group from `entitlement.Service`:

- `ToChange` for the settings of the feature. After the end of the license, they answer 403 with `license_expired`.
- `ToUse` for what goes on after the end.

Without a license, both answer 403 with `license_required`. Add the operation to the list in `TestOperationsThatNeedALicense`. Exporting data and free features never need a license.

## Test keys

`license/testdata/test-private-key.pem` is public. Only builds with the tag `devkeys` accept what it signs, and only they have the fake payment provider. They say so in their log. `make e2e` and the tests of `make check-ee` use such a build. Never publish one.

```sh
install -m 600 ee/license/testdata/test-private-key.pem /tmp/test-private-key.pem
go run -tags "ee devkeys" ./cmd/pacetion license create -private-key /tmp/test-private-key.pem -holder "Test"
```
