import { queryOptions } from "@tanstack/react-query";
import type { Client } from "openapi-fetch";
import { api, ApiError } from "../api/client";
import type { components, paths } from "./schema";

export type License = components["schemas"]["LicenseBody"];
export type SAMLSettings = components["schemas"]["SettingsBody"];
export type LicenseFeature = components["schemas"]["LicenseFeatureBody"];

/** The same client, with the operations that only builds with paid features have. */
export const paidApi = api as unknown as Client<paths>;

export const licenseQuery = queryOptions({
  queryKey: ["license"],
  queryFn: async ({ signal }) => (await paidApi.GET("/api/v1/instance/license", { signal })).data!,
});

/** The settings of SAML, or null when this installation never had a license for it. */
export const samlQuery = queryOptions({
  queryKey: ["saml"],
  queryFn: async ({ signal }) => {
    try {
      return (await paidApi.GET("/api/v1/instance/saml", { signal })).data!;
    } catch (error) {
      if (error instanceof ApiError && error.code === "license_required") return null;
      throw error;
    }
  },
});

/** The last day of a license, which ends at midnight UTC. */
export const lastDay = (at: string) => new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short", year: "numeric", timeZone: "UTC" }).format(new Date(at));
