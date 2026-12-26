import { ApiError, type Attachment, type PageFile } from "./client";

/** What a request needs to send a file as it is, instead of JSON. */
export const fileBody = async (file: File, type = "application/octet-stream") => ({
  headers: { "Content-Type": type },
  // The generated type of a file is a text.
  body: (await file.arrayBuffer()) as unknown as string,
  bodySerializer: (body: unknown) => body as ArrayBuffer,
});

const inWorkspace = (slug: string) => `/api/v1/workspaces/${encodeURIComponent(slug)}`;

/** Where the content of these is, for links and images. */
export const attachmentUrl = (slug: string, id: string) => `${inWorkspace(slug)}/attachments/${id}/file`;
export const pictureUrl = (slug: string, id: string) => `${inWorkspace(slug)}/pictures/${id}`;
export const logoUrl = (slug: string, id: string) => `${inWorkspace(slug)}/logo/${id}`;

export const pageFileUrl = (slug: string, id: string) => `${inWorkspace(slug)}/page-files/${id}`;

type Sending<Sent> = {
  /** Rejects with an ApiError. It never settles after stop. */
  done: Promise<Sent>;
  stop: () => void;
};

type OnProgress = (sent: number) => void;

/** Sends a file for a work item. With `draft` it waits for a comment, and nobody sees it before that. */
export const sendAttachment = (slug: string, item: string, file: File, draft: boolean, onProgress: OnProgress) =>
  send<Attachment>(`${inWorkspace(slug)}/work-items/${item}/attachments?${new URLSearchParams({ name: file.name, ...(draft && { draft: "true" }) })}`, file, onProgress);

/** Sends an image for the text of a page. Nobody sees it before the text has it. */
export const sendPageFile = (slug: string, page: string, file: File, onProgress: OnProgress) =>
  send<PageFile>(`${inWorkspace(slug)}/pages/${page}/files?${new URLSearchParams({ name: file.name })}`, file, onProgress);

/** This is not fetch, which cannot tell how much of a request has been sent. */
function send<Sent>(url: string, file: File, onProgress: OnProgress): Sending<Sent> {
  const request = new XMLHttpRequest();
  const failed = (status: number, problem: object) => new ApiError(new Request(new URL(url, window.location.origin), { method: "POST" }), status, problem);
  const done = new Promise<Sent>((resolve, reject) => {
    request.upload.addEventListener("progress", ({ loaded }) => onProgress(loaded));
    request.addEventListener("load", () => {
      // A proxy in front of Pacetion may answer with something else than JSON.
      let body: unknown;
      try {
        body = JSON.parse(request.responseText);
      } catch {
        body = {};
      }
      if (request.status === 201) resolve(body as Sent);
      else reject(failed(request.status, body as object));
    });
    request.addEventListener("error", () => reject(failed(0, { code: "network_error", detail: "The connection was lost." })));
  });
  request.open("POST", url);
  request.setRequestHeader("Content-Type", "application/octet-stream");
  request.send(file);
  return { done, stop: () => request.abort() };
}
