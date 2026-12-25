import { vi } from "vitest";
import type { Attachment } from "../api/client";
import type { Answer } from "./server";

/** A request that sends a file. The test says how far it gets. */
export class FakeUpload {
  readonly upload = new EventTarget();
  readonly #events = new EventTarget();
  status = 0;
  responseText = "";
  method = "";
  url = new URL("http://localhost");
  file!: File;
  aborted = false;

  open(method: string, url: string) {
    this.method = method;
    this.url = new URL(url, "http://localhost");
  }
  setRequestHeader() {}
  addEventListener(type: string, listener: () => void) {
    this.#events.addEventListener(type, listener);
  }
  send(file: File) {
    this.file = file;
    uploads.push(this);
  }
  abort() {
    this.aborted = true;
  }

  /** The server has this many bytes. */
  reach(loaded: number) {
    this.upload.dispatchEvent(Object.assign(new Event("progress"), { loaded }));
  }
  answer({ status = 201, body }: Answer) {
    this.status = status;
    this.responseText = typeof body === "string" ? body : JSON.stringify(body);
    this.#events.dispatchEvent(new Event("load"));
  }
  succeed(file: Attachment) {
    this.answer({ body: file });
  }
  lose() {
    this.#events.dispatchEvent(new Event("error"));
  }
}

let uploads: FakeUpload[] = [];

/** Replaces the requests that send files. Returns those that were made, the oldest first. */
export function fakeUploads(): FakeUpload[] {
  uploads = [];
  vi.stubGlobal("XMLHttpRequest", FakeUpload);
  return uploads;
}

/** A file of any size, without its content. */
export const fileOf = (name: string, size: number, type = "") => Object.defineProperty(new File(["x"], name, { type }), "size", { value: size });

/** What an event has that brings files from outside. */
export const transferOf = (files: File[], types = ["Files"], folders: File[] = []) => ({
  files,
  types,
  items: files.map((file) => ({ kind: "file", getAsFile: () => file, webkitGetAsEntry: () => ({ isDirectory: folders.includes(file) }) })),
});
