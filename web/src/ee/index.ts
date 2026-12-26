import { Audit02Icon, File02Icon, Key01Icon } from "@hugeicons/core-free-icons";
import type { PaidParts } from "../paid";
import { AuditLogScreen } from "./audit-log";
import { BillingScreen } from "./billing";
import { LicenseNotice } from "./license-notice";
import { LicenseScreen } from "./license";
import { PlanNotice } from "./plan-notice";
import { licenseQuery, samlQuery } from "./queries";
import { SAMLScreen } from "./saml";
import { ComeBack, ConnectScreen, ContinueWithSSO, RefusedScreen } from "./sso";

export const paid: PaidParts = {
  installationPages: {
    license: { title: "License", icon: File02Icon, load: (queryClient) => queryClient.fetchQuery(licenseQuery), Component: LicenseScreen },
    saml: { title: "SAML", icon: Key01Icon, load: (queryClient) => queryClient.fetchQuery(samlQuery), Component: SAMLScreen },
  },
  workspacePages: {
    billing: { title: "Billing", icon: File02Icon, permission: "billing.manage", feature: "billing", cloud: true, Component: BillingScreen },
    "audit-log": { title: "Audit log", icon: Audit02Icon, permission: "audit_log.view", feature: "audit_log", Component: AuditLogScreen },
  },
  InstallationNotice: LicenseNotice,
  PlanNotice,
  signIn: { feature: "saml", Button: ContinueWithSSO, pages: { connect: ConnectScreen, refused: RefusedScreen, back: ComeBack } },
};
