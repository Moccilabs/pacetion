import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { type FormEvent, type ReactNode, useState } from "react";
import type { User, Workspace } from "../api/client";
import { Badge } from "../components/badge";
import { Button } from "../components/button";
import { Alert } from "../components/feedback";
import { TextAreaField } from "../components/field";
import { Modal, ModalActions } from "../components/modal";
import { useAccessCheck } from "../screens/members/table-parts";
import { SettingsPage } from "../screens/settings/settings-page";
import { codeOf } from "../screens/settings/use-workspace-settings";
import { count } from "../time";
import { lastDay, type License, type LicenseFeature, licenseQuery, paidApi } from "./queries";

export function LicenseScreen({ user, workspace }: { user: User; workspace: Workspace }) {
  const { data: license, error } = useQuery(licenseQuery);
  useAccessCheck(error);
  return (
    <SettingsPage
      user={user}
      workspace={workspace}
      title="License"
      description="Paid features for this installation. Everyone can use them, whatever the number of users."
      aside={
        <section aria-label="When a license ends" className="flex flex-col gap-2 rounded-lg border border-border bg-warning-muted p-3.5 text-[12px]">
          <h2 className="text-[13px] font-semibold text-warning">When a license ends</h2>
          <p>Your data stays and can be exported.</p>
          <p>SAML sign-in and the audit log keep running, but their settings are locked.</p>
        </section>
      }
    >
      {license ? (
        <>
          <CurrentLicense license={license} />
          <LicenseKey license={license} />
          <PaidFeatures features={license.features} />
        </>
      ) : (
        error && <Alert title="Couldn't load the license">{error.message}</Alert>
      )}
    </SettingsPage>
  );
}

function LicenseCard({ title, description, children }: { title: string; description?: string; children: ReactNode }) {
  return (
    <section aria-label={title} className="overflow-hidden rounded-lg border border-border bg-card">
      <div className="flex flex-col gap-[3px] border-b border-border px-[18px] py-3.5">
        <h2 className="text-[14px] font-semibold">{title}</h2>
        {description && <p className="text-[13px] text-muted-foreground">{description}</p>}
      </div>
      {children}
    </section>
  );
}

function CurrentLicense({ license }: { license: License }) {
  return (
    <LicenseCard title="Current license">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2 p-[18px]">
        <StateBadge license={license} />
        <p className="min-w-0 flex-1 basis-40 text-[14px] font-semibold break-words">{license.state === "none" ? "This installation has no license" : license.holder}</p>
        <p className="text-[13px] text-muted-foreground">
          {license.state === "none" ? "All free features work without one" : `${license.state === "ended" ? "Ended on" : "Valid until"} ${lastDay(license.valid_until!)}`}
        </p>
      </div>
    </LicenseCard>
  );
}

function StateBadge({ license }: { license: License }) {
  if (license.state === "none") return <Badge>None</Badge>;
  if (license.state === "ended") {
    return (
      <Badge tone="destructive" dot>
        Ended
      </Badge>
    );
  }
  return (
    <Badge tone={license.ends_soon ? "warning" : "success"} dot>
      {license.ends_soon ? `Active, ${count(license.days_left, "day")} left` : "Active"}
    </Badge>
  );
}

function LicenseKey({ license }: { license: License }) {
  const queryClient = useQueryClient();
  const [key, setKey] = useState("");
  const [isEmpty, setEmpty] = useState(false);
  const save = useMutation({
    mutationFn: async (body: { key: string; version: number; accept_older?: boolean }) => (await paidApi.PUT("/api/v1/instance/license", { body })).data!,
    onSuccess: (saved) => {
      queryClient.setQueryData(licenseQuery.queryKey, saved);
      setKey("");
    },
    onError: () => queryClient.invalidateQueries({ queryKey: licenseQuery.queryKey }),
  });
  useAccessCheck(save.error);
  const isOlder = codeOf(save.error) === "license_key_older";

  const submit = (event: FormEvent) => {
    event.preventDefault();
    setEmpty(!key.trim());
    if (key.trim()) save.mutate({ key, version: license.version });
  };

  return (
    <LicenseCard title="License key" description="Checked on this server. No internet connection is needed.">
      <form noValidate onSubmit={submit}>
        <div className="p-[18px]">
          <TextAreaField
            label="License key"
            hideLabel
            name="key"
            placeholder="Paste the key from your purchase email"
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            size="medium"
            value={key}
            error={isEmpty ? "Paste a license key." : isOlder ? undefined : save.error?.message}
            onChange={(event) => {
              setKey(event.target.value);
              setEmpty(false);
              if (!save.isPending) save.reset();
            }}
          />
        </div>
        <div className="flex items-center justify-between gap-3 border-t border-border bg-sidebar px-[18px] py-3 text-[13px]">
          <p aria-live="polite" className="text-muted-foreground">
            {save.isSuccess && "Saved. The paid features of this license are on."}
          </p>
          <Button type="submit" size="small" loading={save.isPending}>
            Save key
          </Button>
        </div>
      </form>
      {isOlder && (
        <Modal title="Replace the license with one that ends earlier?" description={save.error?.message} onClose={() => save.reset()}>
          <ModalActions>
            <Button variant="outline" onClick={() => save.reset()}>
              Cancel
            </Button>
            {/* What was refused, and not the license that is loaded now: it may have changed since. */}
            <Button onClick={() => save.mutate({ ...save.variables!, accept_older: true })}>Replace license</Button>
          </ModalActions>
        </Modal>
      )}
    </LicenseCard>
  );
}

const names: Record<string, string> = { saml: "SAML sign-in", audit_log: "Audit log" };
const states: Record<LicenseFeature["state"], { text: string; tone: string }> = {
  active: { text: "On", tone: "text-success" },
  ended: { text: "Settings locked", tone: "text-warning" },
  none: { text: "Off", tone: "text-muted-foreground" },
};

function PaidFeatures({ features }: { features: LicenseFeature[] }) {
  return (
    <LicenseCard title="Paid features">
      <ul>
        {features
          .filter(({ name }) => name in names)
          .map(({ name, state }) => (
            <li key={name} className="flex min-h-12 items-center justify-between gap-2.5 border-b border-border px-[18px] text-[14px] last:border-b-0">
              {names[name]}
              <span className={`text-[13px] ${states[state].tone}`}>{states[state].text}</span>
            </li>
          ))}
      </ul>
    </LicenseCard>
  );
}
