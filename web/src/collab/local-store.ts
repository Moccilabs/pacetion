/** What a tab has typed into a text and the server has not stored yet. */
export type Kept = {
  /** Of the tab that keeps it. */
  id: string;
  /** Nobody else who uses this browser gets to see it, or sends it. */
  person: string;
  /** Names the text. */
  key: string;
  update: Uint8Array;
};

export type LocalStore = {
  load: (person: string, key: string) => Promise<Kept[]>;
  save: (kept: Kept) => Promise<void>;
  /** Removes records. One that is given with its update stays if there is another update in it by now. */
  remove: (records: Pick<Kept, "id">[] | Kept[]) => Promise<void>;
  /** Whether there is anything of this person. */
  has: (person: string) => Promise<boolean>;
  forget: (person: string) => Promise<void>;
};

const name = "unsent";

const done = <Result>(request: IDBRequest<Result>) =>
  new Promise<Result>((resolve, reject) => {
    request.addEventListener("success", () => resolve(request.result));
    request.addEventListener("error", () => reject(request.error));
  });

let database: Promise<IDBDatabase> | undefined;

function connect(): Promise<IDBDatabase> {
  database ??= new Promise<IDBDatabase>((resolve, reject) => {
    const request = indexedDB.open("pacetion", 1);
    request.addEventListener("upgradeneeded", () => request.result.createObjectStore(name, { keyPath: "id" }).createIndex("person", "person"));
    request.addEventListener("success", () => {
      const opened = request.result;
      // Another tab has a newer version, or somebody has deleted the data of this site.
      const forget = () => {
        opened.close();
        database = undefined;
      };
      opened.addEventListener("versionchange", forget);
      opened.addEventListener("close", forget);
      resolve(opened);
    });
    request.addEventListener("error", () => reject(request.error));
  }).catch((error: unknown) => {
    database = undefined;
    throw error;
  });
  return database;
}

/** Runs fn in one transaction, and waits until the browser has written everything. */
async function within<Result>(mode: IDBTransactionMode, fn: (store: IDBObjectStore) => Promise<Result>): Promise<Result> {
  const transaction = (await connect()).transaction(name, mode);
  const isWritten = new Promise<void>((resolve, reject) => {
    transaction.addEventListener("complete", () => resolve());
    transaction.addEventListener("abort", () => reject(transaction.error));
  });
  const [result] = await Promise.all([fn(transaction.objectStore(name)), isWritten]);
  return result;
}

const isSame = (one: Uint8Array, other: Uint8Array) => one.length === other.length && one.every((byte, at) => byte === other[at]);

/** The store of this browser. It fails where the browser has none, such as in some private windows. */
export const localStore: LocalStore = {
  load: (person, key) => within("readonly", async (store) => ((await done(store.index("person").getAll(person))) as Kept[]).filter((kept) => kept.key === key)),
  save: (kept) => within("readwrite", async (store) => void (await done(store.put(kept)))),
  remove: (records) =>
    within("readwrite", async (store) => {
      await Promise.all(
        records.map(async (record) => {
          const update = "update" in record ? record.update : undefined;
          const now = (await done(store.get(record.id))) as Kept | undefined;
          if (now && (!update || isSame(now.update, update))) await done(store.delete(record.id));
        }),
      );
    }),
  has: (person) => within("readonly", async (store) => (await done(store.index("person").count(person))) > 0),
  forget: (person) =>
    within("readwrite", async (store) => {
      const ids = await done(store.index("person").getAllKeys(person));
      await Promise.all(ids.map((id) => done(store.delete(id))));
    }),
};
