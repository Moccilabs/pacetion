/** What the web app and the collab service say to each other next to the protocol of Hocuspocus. */

/** Why the service does not let somebody in, or ends a connection. */
export const reasons = {
  /** The token is not valid, or the user may no longer do what it says. Ask the app again, which knows more. */
  ended: "access_ended",
  /** The service or the app does not work at this moment, or is being updated. */
  unavailable: "unavailable",
  /** The change would make the text larger than one may be. */
  tooLarge: "document_too_large",
  /** The text cannot be made ready for editing without changing it. It can be read all the same. */
  unreadable: "document_unreadable",
} as const;

/** How the WebSocket ends then: a close code that is free for own use. */
export const closeCode = 4000;

/** How large one message may be. The WebSocket ends with the code 1009 after a larger one. */
export const maxMessageBytes = 5 * 1024 * 1024;
/** How large all changes of a text together may get. */
export const maxStateBytes = 10 * 1024 * 1024;

const prefix = "stored:";

/** Says that the server has stored a text as it was in this snapshot (Y.encodeSnapshot). */
export function sayStored(snapshot: Uint8Array): string {
  let binary = "";
  for (let at = 0; at < snapshot.length; at += 0x8000) binary += String.fromCharCode(...snapshot.subarray(at, at + 0x8000));
  return prefix + btoa(binary);
}

/** Returns the snapshot, or undefined if the message says something else. */
export function readStored(message: string): Uint8Array | undefined {
  if (!message.startsWith(prefix)) return undefined;
  return Uint8Array.from(atob(message.slice(prefix.length)), (character) => character.charCodeAt(0));
}
