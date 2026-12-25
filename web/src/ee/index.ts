import { File02Icon } from "@hugeicons/core-free-icons";
import type { PaidParts } from "../paid";
import { LicenseNotice } from "./license-notice";
import { LicenseScreen } from "./license";
import { licenseQuery } from "./queries";

export const paid: PaidParts = {
  installationPages: {
    license: { title: "License", icon: File02Icon, load: (queryClient) => queryClient.fetchQuery(licenseQuery), Component: LicenseScreen },
  },
  InstallationNotice: LicenseNotice,
};
