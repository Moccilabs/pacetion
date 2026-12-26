import { readFileSync } from "node:fs";
import { appAt } from "./app";
import { log, logConsole } from "./log";
import { createService } from "./service";

/** The secret that the Go server has, too: from the variable, or from the file that `pacetion migrate` made. */
function readSecret(): string {
  const file = process.env.PACETION_INTERNAL_SECRET_FILE || "/run/pacetion/internal-secret";
  const secret = process.env.PACETION_INTERNAL_SECRET?.trim() || readFileSync(file, "utf8").trim();
  if (secret.length < 32) throw new Error("PACETION_INTERNAL_SECRET must have at least 32 characters");
  return secret;
}

/** Reads ":8081" and "127.0.0.1:8081". */
function readAddress(): { host?: string; port: number } {
  const address = process.env.PACETION_COLLAB_LISTEN_ADDR || ":8081";
  const at = address.lastIndexOf(":");
  const port = Number(address.slice(at + 1));
  if (at < 0 || !Number.isInteger(port) || port < 0 || port > 65_535) throw new Error("PACETION_COLLAB_LISTEN_ADDR must look like :8081");
  return { port, ...(at > 0 && { host: address.slice(0, at) }) };
}

logConsole();
// Something that nobody waits for has failed. All texts of the others are in this process, so it goes on.
process.on("unhandledRejection", (error) => log("ERROR", "something failed", { error }));

try {
  const secret = readSecret();
  const url = process.env.PACETION_APP_INTERNAL_URL || "http://app:8090";
  const service = createService({ app: appAt(url, secret), secret });
  const port = await service.listen(readAddress());
  log("INFO", "listening", { port });
  const stop = () => {
    log("INFO", "stopping");
    void service.stop().then(
      () => process.exit(0),
      (error: unknown) => {
        log("ERROR", "cannot stop properly", { error });
        process.exit(1);
      },
    );
  };
  process.once("SIGTERM", stop);
  process.once("SIGINT", stop);
} catch (error) {
  log("ERROR", "cannot start", { error });
  process.exit(1);
}
