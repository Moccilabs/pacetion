/** The internal API of the Go server, which is the only way to the database (AD-6, AD-8). */

export type DocumentPath = { workspaceId: string; documentId: string };

export type Visitor = { user_id: string; name: string; session_id: string; write: boolean; schema_version: number };

export type StoredText = {
  /** null as long as nobody has opened the text. */
  state: Uint8Array | null;
  /** The blocks that the first state is made of. */
  seed: unknown[];
  version: number;
  schemaVersion: number;
};

export type Change = {
  /** The version that the state comes from. */
  version: number;
  schemaVersion: number;
  state: Uint8Array;
  /** The first state, which only counts when nobody else has stored one. */
  first?: boolean;
  /** The same blocks for reading, or null when they cannot be read. */
  content?: unknown[] | null;
  /** Who has typed, the latest at the end. */
  userIds?: string[];
};

export type OpenConnection = DocumentPath & { userId: string; sessionId: string; write: boolean };

/** The server gave an answer, and it is not the one that was asked for. */
export class Refusal extends Error {
  readonly status: number;
  constructor(status: number, code: string) {
    super(`the app answered ${status} ${code}`);
    this.status = status;
  }
}

export type App = {
  connect: (path: DocumentPath, token: string) => Promise<Visitor>;
  load: (path: DocumentPath) => Promise<StoredText>;
  /** Returns the new version. */
  store: (path: DocumentPath, change: Change) => Promise<number>;
  /** Returns the places in the list of those whose user may no longer do what they could. */
  ended: (connections: OpenConnection[], timeout: number) => Promise<number[]>;
};

/** Loading and storing may take a while for a large text. */
const timeout = 15_000;

const at = ({ workspaceId, documentId }: DocumentPath) => `/workspaces/${workspaceId}/documents/${documentId}`;

export function appAt(url: string, secret: string): App {
  const call = async <Answer>(method: string, path: string, body?: unknown, within = timeout): Promise<Answer> => {
    const response = await fetch(new URL(`/internal/v1${path}`, url), {
      method,
      headers: { Authorization: `Bearer ${secret}`, "Content-Type": "application/json" },
      ...(body !== undefined && { body: JSON.stringify(body) }),
      signal: AbortSignal.timeout(within),
    });
    const answer = await response.json();
    if (!response.ok) throw new Refusal(response.status, String((answer as { code?: string }).code));
    return answer as Answer;
  };
  return {
    connect: (path, token) => call("POST", `${at(path)}/connect`, { token }),
    load: async (path) => {
      const stored = await call<{ state: string | null; seed: unknown[]; version: number; schema_version: number }>("GET", at(path));
      return { state: stored.state === null ? null : Buffer.from(stored.state, "base64"), seed: stored.seed, version: stored.version, schemaVersion: stored.schema_version };
    },
    store: async (path, { version, schemaVersion, state, first = false, content = null, userIds = [] }) => {
      const body = { version, first, schema_version: schemaVersion, state: Buffer.from(state).toString("base64"), content, user_ids: userIds };
      return (await call<{ version: number }>("PUT", at(path), body)).version;
    },
    ended: async (connections, within) => {
      const body = connections.map((c) => ({ workspace_id: c.workspaceId, document_id: c.documentId, user_id: c.userId, session_id: c.sessionId, write: c.write }));
      return (await call<{ ended: number[] }>("POST", "/access", { connections: body }, within)).ended;
    },
  };
}
