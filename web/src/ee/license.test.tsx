import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test } from "vitest";
import { heading, open, press } from "../test/open";
import { acme, acmeAs, fakeServer, problem, rafi } from "../test/server";
import type { License } from "./queries";

const page = "/acme/settings/license";
const get = "GET /api/v1/instance/license";
const put = "PUT /api/v1/instance/license";

const feature = (state: License["state"]) => [
  { name: "saml", state },
  { name: "audit_log", state },
  { name: "from_the_future", state },
];
const none: License = { state: "none", version: 0, ends_soon: false, days_left: 0, features: feature("none") };
const active: License = { state: "active", version: 1, holder: "Acme Inc.", valid_until: "2027-12-24T23:59:59Z", ends_soon: false, days_left: 364, features: feature("active") };
const soon: License = { ...active, ends_soon: true, days_left: 12 };
const ended: License = { ...active, state: "ended", days_left: 0, features: feature("ended") };

/** An installation with paid features. */
function paidServer(license: License, user = rafi) {
  const server = fakeServer({ user, workspaces: [acme] });
  let stored = license;
  server.on("GET /api/v1/instance", () => ({ body: { version: "0.1.0", edition: "enterprise", features: [], setup_required: false } }));
  server.on(get, () => ({ body: stored }));
  return { ...server, store: (next: License) => (stored = next) };
}

const card = (name: string) => within(screen.getByRole("region", { name }));
const key = () => screen.getByLabelText<HTMLTextAreaElement>("License key", { selector: "textarea" });
const dialog = () => screen.findByRole("dialog", { name: "Replace the license with one that ends earlier?" });
const menu = async () => (await screen.findByRole("navigation", { name: "Settings" })).textContent;

describe("the License page", () => {
  test("shows the holder, the end and the features", async () => {
    paidServer(active);
    open(page);
    await heading("License");
    expect(card("Current license").getByText("Active")).toBeTruthy();
    expect(card("Current license").getByText("Acme Inc.")).toBeTruthy();
    expect(card("Current license").getByText("Valid until 24 Dec 2027")).toBeTruthy();
    expect(card("Paid features").getAllByRole("listitem").map((row) => row.textContent)).toEqual(["SAML sign-inOn", "Audit logOn"]);
    expect(screen.queryByRole("complementary", { name: "License" })).toBeNull();
    expect(await menu()).toContain("InstallationLicense");
  });

  test.each([
    ["none", none, "None", "All free features work without one", "Off"],
    ["ended", ended, "Ended", "Ended on 24 Dec 2027", "Settings locked"],
    ["about to end", soon, "Active, 12 days left", "Valid until 24 Dec 2027", "On"],
  ])("tells when the license is %s", async (_, license, badge, date, state) => {
    paidServer(license);
    open(page);
    await heading("License");
    expect(card("Current license").getByText(badge)).toBeTruthy();
    expect(card("Current license").getByText(date)).toBeTruthy();
    expect(card("Paid features").getAllByText(state)).toHaveLength(2);
  });

  test("saves a key", async () => {
    const server = paidServer(none);
    server.on(put, () => {
      server.store(active);
      return { body: active };
    });
    open(page);
    await heading("License");
    await press("Save key");
    expect(screen.getByText("Paste a license key.")).toBeTruthy();
    expect(server.sent(put)).toEqual([]);

    await userEvent.type(key(), "PACETION-1.abc.def");
    expect(screen.queryByText("Paste a license key.")).toBeNull();
    await press("Save key");
    expect(await screen.findByText("Saved. The paid features of this license are on.")).toBeTruthy();
    expect(server.sent(put)).toEqual([{ key: "PACETION-1.abc.def", version: 0 }]);
    expect(key().value).toBe("");
    expect(card("Current license").getByText("Acme Inc.")).toBeTruthy();
  });

  test("keeps a refused key in the field and says why", async () => {
    const server = paidServer(active);
    server.on(put, () => problem(422, "license_key_signature", "This license key was changed after it was made."));
    open(page);
    await heading("License");
    await userEvent.type(key(), "broken");
    await press("Save key");
    expect(await screen.findByText("This license key was changed after it was made.")).toBeTruthy();
    expect(key().value).toBe("broken");
    expect(key().getAttribute("aria-invalid")).toBe("true");
    expect(card("Current license").getByText("Active")).toBeTruthy();
    await userEvent.type(key(), "x");
    expect(screen.queryByText("This license key was changed after it was made.")).toBeNull();
  });

  test("asks before a key that ends earlier replaces the license", async () => {
    const server = paidServer(active);
    server.on(put, ({ body }) =>
      (body as { accept_older?: boolean }).accept_older
        ? { body: { ...active, version: 2, holder: "Short" } }
        : problem(409, "license_key_older", "This key ends on 1 Mar 2027. The current license is valid until 24 Dec 2027."),
    );
    open(page);
    await heading("License");
    await userEvent.type(key(), "older");
    await press("Save key");
    expect((await dialog()).textContent).toContain("This key ends on 1 Mar 2027.");
    await userEvent.click(within(await dialog()).getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog", { name: /Replace/ })).toBeNull();
    expect(key().value).toBe("older");
    expect(server.sent(put)).toHaveLength(1);

    await press("Save key");
    await userEvent.click(within(await dialog()).getByRole("button", { name: "Replace license" }));
    await waitFor(() => expect(card("Current license").getByText("Short")).toBeTruthy());
    expect(server.sent(put).at(-1)).toEqual({ key: "older", version: 1, accept_older: true });
  });

  test("never replaces a license that somebody else saved while it asked", async () => {
    const server = paidServer(active);
    server.on(put, ({ body }) => {
      server.store({ ...active, version: 2, holder: "Someone else" });
      return (body as { version: number }).version === 1 && server.sent(put).length === 1
        ? problem(409, "license_key_older", "This key ends on 1 Mar 2027.")
        : problem(409, "version_conflict", "Someone else saved a license key in the meantime.");
    });
    open(page);
    await heading("License");
    await userEvent.type(key(), "older");
    await press("Save key");
    await dialog();
    await waitFor(() => expect(screen.getByText("Someone else")).toBeTruthy()); // the page has the new version now
    await userEvent.click(within(await dialog()).getByRole("button", { name: "Replace license" }));
    expect(await screen.findByText("Someone else saved a license key in the meantime.")).toBeTruthy();
    expect(server.sent(put).at(-1)).toEqual({ key: "older", version: 1, accept_older: true });
    expect(screen.queryByRole("dialog", { name: /Replace/ })).toBeNull();
  });

  test("shows what somebody else saved, and bases the next try on it", async () => {
    const server = paidServer(none);
    server.on(put, () => {
      server.store({ ...active, version: 5, holder: "Someone else" });
      return problem(409, "version_conflict", "Someone else saved a license key in the meantime.");
    });
    open(page);
    await heading("License");
    await userEvent.type(key(), "mine");
    await press("Save key");
    expect(await screen.findByText("Someone else saved a license key in the meantime.")).toBeTruthy();
    expect(await screen.findByText("Someone else")).toBeTruthy();
    expect(key().value).toBe("mine");
    await press("Save key");
    await waitFor(() => expect(server.sent(put).at(-1)).toEqual({ key: "mine", version: 5 }));
  });
});

describe("the reminder", () => {
  test("is on every page for admins of the installation", async () => {
    paidServer(soon);
    open("/acme");
    const notice = await screen.findByRole("complementary", { name: "License" });
    expect(notice.textContent).toContain("Your license ends on 24 Dec 2027, in 12 days.");
    await userEvent.click(within(notice).getByRole("link", { name: "Go to License" }));
    await heading("License");
  });
});

describe("nobody else sees that there is a License page", () => {
  test("not somebody who does not manage the installation", async () => {
    const server = paidServer(soon, { ...rafi, is_instance_admin: false });
    open(page);
    await heading("This page wandered off");
    expect(server.asked(get)).toEqual([]);
  });

  test("not somebody who has just lost that right", async () => {
    paidServer(active).on(get, () => problem(404, "not_found"));
    open(page);
    await heading("This page wandered off");
  });

  test("not on a server without paid features", async () => {
    const server = fakeServer({ user: rafi, workspaces: [acmeAs("owner")] });
    open(page);
    await heading("This page wandered off");
    expect(server.asked(get)).toEqual([]);
  });

  test("and no other address leads to a page by accident", async () => {
    paidServer(active);
    open("/acme/settings/constructor");
    await heading("This page wandered off");
  });
});
