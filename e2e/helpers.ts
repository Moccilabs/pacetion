import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { type AddressInfo, connect } from "node:net";
import { createServer as createTLSServer } from "node:tls";
import { expect, type Locator, type Page, test } from "@playwright/test";

export const password = "correct horse battery";
/** What the server knows about texts. It refuses to store those of an older editor. */
export const schemaVersion = (JSON.parse(readFileSync("../packages/editor-schema/schema.json", "utf8")) as { "x-schema-version": number })["x-schema-version"];
export const heading = (page: Page, name: string) => page.getByRole("heading", { name, exact: true });

/** Runs docker compose for the installation under test. In a full run, the log of the app has several megabytes. */
export const compose = (...args: string[]) => composeWith("", ...args);
export const composeWith = (input: string, ...args: string[]) => execFileSync("docker", ["compose", ...args], { cwd: "..", encoding: "utf8", input, maxBuffer: 64 << 20 });

/** The same for the other installations. e2e/run.sh starts them like this. */
const other =
  (name: string, env: Record<string, string>) =>
  (...args: string[]) =>
    execFileSync("docker", ["compose", ...args], {
      cwd: "..",
      encoding: "utf8",
      stdio: ["ignore", "pipe", "pipe"],
      env: { ...process.env, COMPOSE_PROJECT_NAME: `${process.env.COMPOSE_PROJECT_NAME}-${name}`, PACETION_PORT: "127.0.0.1:0", ...env },
    }).trim();
/** It sells licenses. */
export const seller = other("seller", { COMPOSE_FILE: `${process.env.COMPOSE_FILE}:e2e/sales.yaml` });
/** It has an https address, which SAML needs. */
export const sso = other("sso", { PACETION_BASE_URL: "https://pacetion.example" });
/** It is in cloud mode. */
export const cloud = other("cloud", { COMPOSE_FILE: `${process.env.COMPOSE_FILE}:e2e/cloud.yaml`, PACETION_BASE_URL: "https://cloud.example" });
/** It gives every visitor a workspace of their own. */
export const demo = other("demo", {});

/** Puts https in front of an installation, like the proxy of a real one. `address` is what `docker compose port` says. */
export async function listenWithTLS(certificate: { key: string | Buffer; cert: string | Buffer }, address: string) {
  const [host, port] = address.split(":");
  const proxy = createTLSServer(certificate, (socket) => {
    const upstream = connect(Number(port), host);
    socket.pipe(upstream).pipe(socket);
    socket.on("error", () => upstream.destroy());
    upstream.on("error", () => socket.destroy());
  });
  await new Promise<void>((done) => proxy.listen(0, "127.0.0.1", done));
  return { port: (proxy.address() as AddressInfo).port, close: () => proxy.close() };
}

/** Changes what no user can, such as the time. */
export const sql = (statements: string) => composeWith(statements, "exec", "-T", "postgres", "psql", "-U", "pacetion_owner", "-d", "pacetion", "-v", "ON_ERROR_STOP=1", "-At");

export const serverLog = () => compose("logs", "--no-color", "--no-log-prefix", "app");

/** Runs a command the way the admin of the installation does. */
export const pacetion = (...args: string[]) => compose("exec", "-T", "app", "pacetion", ...args).trim();

/** Saves the page at the three supported widths, and checks that nothing sticks out sideways. A long page needs its own height. */
export async function capture(page: Page, name: string, fullHeight?: number) {
  for (const width of [1440, 768, 390]) {
    await page.setViewportSize({ width, height: fullHeight ?? (width === 390 ? 844 : 900) });
    for (const colorScheme of ["light", "dark"] as const) {
      await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
      const moving = await page.evaluate(() => document.getAnimations().filter((a) => a instanceof CSSTransition).length);
      expect(moving, `${name} still fades between themes with reduced motion`).toBe(0);
      await page.screenshot({ path: `test-results/screens/${name}-${width}-${colorScheme}.png` });
    }
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(overflow, `${name} scrolls sideways at ${width}px`).toBe(0);
    const cut = await page.evaluate(() => [...document.querySelectorAll("main, dialog[open]")].some((box) => box.scrollWidth > box.clientWidth));
    expect(cut, `${name} cuts something off at ${width}px`).toBe(false);
  }
  await page.emulateMedia({ colorScheme: "light" });
  await page.setViewportSize({ width: 1440, height: 900 });
}

/** INV-3: the app never contacts another server, and nothing breaks its own security policy. */
export function watch(page: Page, ...allowed: string[]) {
  page.on("request", (request) => expect.soft(allowed.some((url) => request.url().startsWith(url)), request.url()).toBe(true));
  page.on("console", (message) => {
    expect.soft(message.text()).not.toContain("Content Security Policy");
  });
  page.on("pageerror", (error) => expect.soft(String(error)).toBe(""));
}

/** Every page of a test file is watched. The tests build on each other. */
export function runInOrder() {
  test.describe.configure({ mode: "serial" });
  test.beforeEach(({ page, baseURL }) => watch(page, baseURL!));
}

export async function signIn(page: Page, email: string, secret = password) {
  const answer = await page.request.post("/api/v1/auth/login", { data: { email, password: secret } });
  expect(answer.status()).toBe(200);
}

/** Drops files onto an element, as from a folder of the computer. */
export async function dropFiles(page: Page, target: Locator, files: { name: string; type?: string; content: Buffer }[]) {
  const transfer = await page.evaluateHandle(
    (list) => {
      const dropped = new DataTransfer();
      for (const { name, type, content } of list) dropped.items.add(new File([Uint8Array.from(atob(content), (c) => c.charCodeAt(0))], name, { type }));
      return dropped;
    },
    files.map(({ name, type = "", content }) => ({ name, type, content: content.toString("base64") })),
  );
  await target.dispatchEvent("dragover", { dataTransfer: transfer });
  await target.dispatchEvent("drop", { dataTransfer: transfer });
}

/** A PNG file with a gradient. */
export async function drawPicture(page: Page, width: number, height: number, from: string, to: string) {
  const content = await page.evaluate(
    ([w, h, first, last]) => {
      const canvas = Object.assign(document.createElement("canvas"), { width: w, height: h });
      const context = canvas.getContext("2d")!;
      const gradient = context.createLinearGradient(0, 0, w, h);
      gradient.addColorStop(0, first);
      gradient.addColorStop(1, last);
      context.fillStyle = gradient;
      context.fillRect(0, 0, w, h);
      return canvas.toDataURL("image/png").split(",")[1]!;
    },
    [width, height, from, to] as const,
  );
  return Buffer.from(content, "base64");
}

/** Whether an image has arrived and could be read. */
export const isShown = (image: Locator) => image.evaluate((element: HTMLImageElement) => element.complete && element.naturalWidth > 0);

/** What a text says, without the names at the cursors of others. */
export const wordsOf = (text: Locator) =>
  text.evaluate((element) => {
    const copy = element.cloneNode(true) as Element;
    copy.querySelectorAll(".text-cursor").forEach((cursor) => cursor.remove());
    return copy.textContent;
  });

/** Opens another browser. */
export async function secondBrowser(page: Page, baseURL: string, options: { colorScheme?: "dark" | "light" } = {}) {
  const context = await page.context().browser()!.newContext({ baseURL, ...options });
  const other = await context.newPage();
  watch(other, baseURL);
  return other;
}
