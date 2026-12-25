# Paid features

Everything here and in `web/src/ee/` has a [commercial license](LICENSE). The rest of the repository never depends on it: it builds and passes its tests without both directories. Tests check that only `cmd/pacetion/ee.go` and `web/src/paid.ts` know about this code.

| Path | Content |
|---|---|
| `license` | License keys: their format, the check on the server, the reminder and the command that makes them |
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

## Paid operations of the API

An operation that needs a license is registered on a group from `entitlement.Service`:

- `ToChange` for the settings of the feature. After the end of the license, they answer 403 with `license_expired`.
- `ToUse` for what goes on after the end.

Without a license, both answer 403 with `license_required`. Add the operation to the list in `TestOperationsThatNeedALicense`. Exporting data and free features never need a license.

## Test keys

`license/testdata/test-private-key.pem` is public. Only builds with the tag `devkeys` accept what it signs, and they say so in their log. `make e2e` and the tests of `make check-ee` use such a build. Never publish one.

```sh
install -m 600 ee/license/testdata/test-private-key.pem /tmp/test-private-key.pem
go run -tags "ee devkeys" ./cmd/pacetion license create -private-key /tmp/test-private-key.pem -holder "Test"
```
