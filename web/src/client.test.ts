import { afterEach, expect, test, vi } from "vitest";
import { api } from "./api/client";

afterEach(() => void vi.unstubAllGlobals());

const noAnswer = () => Promise.reject(new TypeError("Failed to fetch"));
const answer = () => Promise.resolve(Response.json({ name: "Rafi" }));

test("loads once more when there was no answer", async () => {
  const fetch = vi.fn().mockImplementationOnce(noAnswer).mockImplementation(answer);
  vi.stubGlobal("fetch", fetch);
  expect((await api.GET("/api/v1/me")).data).toEqual({ name: "Rafi" });
  expect(fetch).toHaveBeenCalledTimes(2);
});

test("gives up when there is still no answer", async () => {
  const fetch = vi.fn(noAnswer);
  vi.stubGlobal("fetch", fetch);
  await expect(api.GET("/api/v1/me")).rejects.toMatchObject({ code: "network_error" });
  expect(fetch).toHaveBeenCalledTimes(2);
});

test("never repeats a change, which may have reached the server", async () => {
  const fetch = vi.fn(noAnswer);
  vi.stubGlobal("fetch", fetch);
  await expect(api.POST("/api/v1/auth/logout")).rejects.toMatchObject({ code: "network_error" });
  expect(fetch).toHaveBeenCalledTimes(1);
});

test("does not repeat what the page no longer wants", async () => {
  const stop = new AbortController();
  const fetch = vi.fn(() => {
    stop.abort();
    return Promise.reject(new DOMException("Aborted", "AbortError"));
  });
  vi.stubGlobal("fetch", fetch);
  await expect(api.GET("/api/v1/me", { signal: stop.signal })).rejects.toThrow("Aborted");
  expect(fetch).toHaveBeenCalledTimes(1);
});
