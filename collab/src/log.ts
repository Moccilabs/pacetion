type Level = "INFO" | "WARN" | "ERROR";

/** Writes one line of JSON, like the Go server. Texts and secrets do not belong in there. */
export function log(level: Level, msg: string, fields: Record<string, unknown> = {}): void {
  const { error, ...rest } = fields;
  const line = { time: new Date().toISOString(), level, msg, service: "collab", ...rest, ...(error !== undefined && { error: level === "ERROR" ? describe(error) : reasonOf(error) }) };
  process.stdout.write(`${JSON.stringify(line)}\n`);
}

/** A failed fetch only says why in its cause. */
const reasonOf = (error: unknown): string => (error instanceof Error ? [error.message, ...(error.cause ? [reasonOf(error.cause)] : [])].join(": ") : describe(error));

const describe = (error: unknown) => (error instanceof Error ? (error.stack ?? error.message) : typeof error === "string" ? error : JSON.stringify(error));

const to =
  (level: Level) =>
  (...parts: unknown[]) =>
    log(level, parts.map(describe).join(" "));

/** Hocuspocus and BlockNote write to the console. */
export function logConsole(): void {
  console.log = to("INFO");
  console.info = to("INFO");
  console.debug = () => {};
  console.warn = to("WARN");
  console.error = to("ERROR");
}
