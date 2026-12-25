import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, type ReactNode, useId, useState } from "react";
import { ApiError, type User, type Workspace } from "../api/client";
import { Badge } from "../components/badge";
import { Button, buttonClass } from "../components/button";
import { useCopy } from "../components/copy";
import { Alert } from "../components/feedback";
import { SelectField, TextAreaField, TextField } from "../components/field";
import { Switch } from "../components/switch";
import { type FieldErrors, useFieldErrors } from "../form";
import { useAccessCheck } from "../screens/members/table-parts";
import { SettingsPage } from "../screens/settings/settings-page";
import { codeOf } from "../screens/settings/use-workspace-settings";
import { count } from "../time";
import { openWindow } from "./leave";
import { lastDay, licenseQuery, paidApi, type SAMLSettings, samlQuery } from "./queries";

type PageProps = { user: User; workspace: Workspace };

export function SAMLScreen({ user, workspace }: PageProps) {
  /** When the last test was before the one that is going on now. */
  const [testing, setTesting] = useState<{ before: string | undefined } | null>(null);
  const { data: saml, error } = useQuery({
    ...samlQuery,
    refetchInterval: ({ state }) => (testing && state.data?.test.at === testing.before ? 2_000 : false),
    refetchOnWindowFocus: "always",
  });
  useAccessCheck(error);
  const isWaiting = testing !== null && saml?.test.at === testing.before;
  return (
    <SettingsPage
      user={user}
      workspace={workspace}
      title="SAML sign-in"
      shortTitle="SAML"
      description="Let people sign in with your company account."
      aside={saml && <Status saml={saml} />}
    >
      {saml === null && <NeedsLicense slug={workspace.slug} />}
      {saml && (
        <>
          {saml.license === "ended" && <LicenseEnded slug={workspace.slug} />}
          {!saml.https && (
            <Alert title="SAML needs https">People open Pacetion with http now. Set PACETION_BASE_URL to an https address, then come back.</Alert>
          )}
          <Settings
            saml={saml}
            slug={workspace.slug}
            isWaiting={isWaiting}
            showsResult={testing !== null && !isWaiting}
            onTest={(saved) => setTesting({ before: saved.test.at })}
            onTestFailed={() => setTesting(null)}
          />
        </>
      )}
      {saml === undefined && error && <Alert title="Couldn't load the settings">{error.message}</Alert>}
    </SettingsPage>
  );
}

function Step({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section aria-label={title} className="overflow-hidden rounded-lg border border-border bg-card">
      <h2 className="border-b border-border px-[18px] py-3 text-[14px] leading-5 font-semibold">{title}</h2>
      {children}
    </section>
  );
}

function Status({ saml }: { saml: SAMLSettings }) {
  const row = "flex items-center justify-between gap-3";
  return (
    <section aria-label="Status" className="flex flex-col gap-2 rounded-lg border border-border bg-card p-4 text-[13px] leading-[18px]">
      <h2 className="font-semibold">Status</h2>
      <p className={row}>
        Last test <span className="font-semibold">{{ none: "Not yet", passed: "Passed", failed: "Failed" }[saml.test.state]}</span>
      </p>
      <p className={row}>
        People using SSO <span className="font-semibold">{saml.people.toLocaleString("en")}</span>
      </p>
    </section>
  );
}

function LicenseLink({ slug, primary = false }: { slug: string; primary?: boolean }) {
  return (
    <Link to="/$slug/settings/$page" params={{ slug, page: "license" }} className={`self-start ${buttonClass({ size: "small", variant: primary ? "default" : "outline" })}`}>
      Go to License
    </Link>
  );
}

function NeedsLicense({ slug }: { slug: string }) {
  return (
    <Step title="SAML sign-in needs a license">
      <div className="flex flex-col gap-4 p-[18px] text-[14px] leading-5">
        <p>
          With SAML, people sign in with their company account, and you end all access of a person in one place. It is part of the paid features for this
          installation.
        </p>
        <LicenseLink primary slug={slug} />
      </div>
    </Step>
  );
}

function LicenseEnded({ slug }: { slug: string }) {
  const { data: license } = useQuery(licenseQuery);
  if (!license) return null;
  // The key may also have been replaced by one without SAML.
  const title = license.state === "ended" ? `Your license ended on ${lastDay(license.valid_until!)}` : "Your license doesn't include SAML sign-in";
  return (
    <section aria-label="License" className="flex flex-col gap-2 rounded-lg border border-border bg-warning-muted p-3.5 text-[12px]">
      <h2 className="text-[13px] font-semibold text-warning">{title}</h2>
      <p>People can still sign in with SSO, and you can turn it off. To change the settings, save a new license key.</p>
      <LicenseLink slug={slug} />
    </section>
  );
}

function CopyField({ label, value }: { label: string; value: string }) {
  const { state, copy } = useCopy();
  const text = { idle: "Copy", copied: "Copied", failed: "Couldn't copy" }[state];
  return (
    <div className="flex items-end gap-2">
      <TextField readOnly label={label} value={value} onClick={(event) => event.currentTarget.select()} />
      <Button variant="outline" aria-label={`${text} ${label}`} className="text-[13px]" onClick={() => copy(value)}>
        <span aria-live="polite">{text}</span>
      </Button>
    </div>
  );
}

const hours = [1, 4, 8, 12] as const;
/** The answer has no ID that Pacetion can use, so the admin may have to name one. */
const problemsWithTheID = ["no_persistent_id", "no_id_attribute", "no_id"];

const draftOf = (saml: SAMLSettings) => ({
  metadata_url: saml.metadata_url,
  metadata_xml: saml.metadata_xml,
  id_attribute: saml.id_attribute,
  session_hours: saml.session_hours,
});

type SettingsProps = {
  saml: SAMLSettings;
  slug: string;
  /** A test is going on in another window. */
  isWaiting: boolean;
  /** One has ended while this page was open. */
  showsResult: boolean;
  /** Gets the settings that are tested. New ones have no result of an earlier test. */
  onTest: (saved: SAMLSettings) => void;
  onTestFailed: () => void;
};

function Settings({ saml, slug, isWaiting, showsResult, onTest, onTestFailed }: SettingsProps) {
  const queryClient = useQueryClient();
  const [draft, setDraft] = useState(() => draftOf(saml));
  // What the draft is based on. It does not follow what others change meanwhile, because the server uses it to notice that (INV-5).
  const [version, setVersion] = useState(saml.version);
  const [conflict, setConflict] = useState<string>();
  const store = (saved: SAMLSettings) => queryClient.setQueryData(samlQuery.queryKey, saved);
  /** Shows what somebody else has saved instead of the draft. */
  const showConflict = (error: Error) => {
    if (!(error instanceof ApiError && error.code === "version_conflict")) return;
    const current = error.current as SAMLSettings;
    store(current);
    setDraft(draftOf(current));
    setVersion(current.version);
    setConflict(error.message);
  };
  const locked = saml.license === "ended";

  const test = useMutation({
    mutationFn: async (opened: NonNullable<ReturnType<typeof openWindow>>) => {
      try {
        const body = { ...draft, session_hours: draft.session_hours as (typeof hours)[number], version };
        const saved = (await paidApi.PUT("/api/v1/instance/saml", { body })).data!;
        store(saved);
        setDraft(draftOf(saved));
        setVersion(saved.version);
        const { data } = await paidApi.POST("/api/v1/instance/saml/test", { body: { version: saved.version, target: `/${slug}/settings/saml` } });
        onTest(saved);
        opened.goTo(data!.url);
      } catch (error) {
        opened.close();
        throw error;
      }
    },
    onError: (error) => {
      onTestFailed();
      showConflict(error);
      if (codeOf(error) === "license_expired") void queryClient.invalidateQueries({ queryKey: samlQuery.queryKey });
    },
  });
  const [blocked, setBlocked] = useState(false);
  const { errors, formError, check, clear } = useFieldErrors(test.error);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    const url = draft.metadata_url.trim();
    const xml = draft.metadata_xml.trim();
    const found: FieldErrors = {};
    if (!url && !xml) found.metadata_url = "Enter the metadata URL, or paste the XML below.";
    if (url && xml) found.metadata_xml = "Use the URL or the XML, not both. Empty the other one.";
    setBlocked(false);
    setConflict(undefined);
    if (!check(event, found)) return;
    const opened = openWindow();
    if (opened) test.mutate(opened);
    else setBlocked(true);
  };
  const field = (name: "metadata_url" | "metadata_xml" | "id_attribute") => ({
    name,
    value: draft[name],
    error: errors[name],
    autoComplete: "off",
    autoCapitalize: "none",
    spellCheck: false,
    onChange: (event: { target: { value: string } }) => {
      setDraft({ ...draft, [name]: event.target.value });
      clear("metadata_url");
      clear(name);
    },
  });
  const showsID = Boolean(saml.id_attribute || draft.id_attribute) || problemsWithTheID.includes(saml.test.problem ?? "");
  const showsTest = !isWaiting && !locked && (saml.test.state === "failed" || (saml.test.state === "passed" && (!saml.enabled || showsResult)));

  return (
    <>
      <Step title="1. Give these to your identity provider">
        <div className="flex flex-col gap-3.5 p-[18px]">
          <CopyField label="Entity ID" value={saml.entity_id} />
          <CopyField label="Sign-in URL (ACS)" value={saml.acs_url} />
        </div>
      </Step>
      <Step title="2. Paste its details here">
        <form noValidate onSubmit={submit}>
          <div className="flex flex-col gap-3.5 p-[18px]">
            {conflict && <Alert title="Your change isn't saved">{conflict}</Alert>}
            {blocked && <Alert title="Your browser blocked the test window">Allow pop-ups for this site, then try again.</Alert>}
            {!conflict && formError && <Alert title="Couldn't save and test">{formError.message}</Alert>}
            <fieldset disabled={locked || !saml.https} className="flex min-w-0 flex-col gap-3.5 disabled:opacity-50">
              <TextField label="Metadata URL" type="url" maxLength={2000} placeholder="https://idp.acme.com/metadata.xml" {...field("metadata_url")} />
              <TextAreaField label="Or metadata XML" size="medium" placeholder="<EntityDescriptor …>" {...field("metadata_xml")} />
              <SelectField
                label="Sign people out after"
                name="session_hours"
                value={draft.session_hours}
                error={errors.session_hours}
                onChange={(event) => setDraft({ ...draft, session_hours: Number(event.target.value) })}
              >
                {hours.map((n) => (
                  <option key={n} value={n}>
                    {count(n, "hour")}
                  </option>
                ))}
              </SelectField>
              {showsID && (
                <TextField
                  label="Attribute with the ID of a person"
                  help="Leave it empty if your identity provider sends a persistent NameID. Never use an email address: it can move to another person."
                  maxLength={300}
                  {...field("id_attribute")}
                />
              )}
            </fieldset>
            {showsTest && <TestResult test={saml.test} />}
          </div>
          <div className="flex items-center justify-between gap-3 border-t border-border bg-sidebar px-[18px] py-3 text-[13px]">
            <p aria-live="polite" className="text-muted-foreground">
              {locked
                ? "The license has ended, so these settings are locked."
                : isWaiting
                  ? "Sign in with your company account in the other window."
                  : "Test the connection before turning it on."}
            </p>
            <Button type="submit" size="small" loading={test.isPending} disabled={locked || !saml.https}>
              Save and test
            </Button>
          </div>
        </form>
      </Step>
      <Switches
        saml={saml}
        onSaved={(saved) => {
          // The own change does not make the draft outdated.
          if (version === saml.version) setVersion(saved.version);
          store(saved);
          setConflict(undefined);
        }}
        onError={showConflict}
      />
    </>
  );
}

function TestResult({ test }: { test: SAMLSettings["test"] }) {
  const passed = test.state === "passed";
  const rows = [
    ["ID", test.id],
    ["Email", test.email],
    ["Name", test.name],
  ].filter(([, value]) => value);
  return (
    <section
      aria-label="Result of the test"
      className={`flex flex-col gap-2 rounded-lg border p-3.5 text-[13px] leading-[18px] ${passed ? "border-border" : "border-destructive-border bg-destructive-muted"}`}
    >
      <p className="flex items-center gap-2 text-muted-foreground">
        <Badge dot tone={passed ? "success" : "destructive"}>
          {passed ? "Test passed" : "Test failed"}
        </Badge>
        {test.at && <time dateTime={test.at}>{moment(test.at)}</time>}
      </p>
      {test.text && <p className="break-words">{test.text}</p>}
      {rows.length > 0 && (
        <dl className="flex flex-col gap-2">
          {rows.map(([name, value]) => (
            <div key={name} className="flex">
              <dt className="w-[76px] shrink-0 text-muted-foreground">{name}</dt>
              <dd className="min-w-0 break-words">{value}</dd>
            </div>
          ))}
        </dl>
      )}
    </section>
  );
}

/** "Today 08:12", or "24 Dec 2027 08:12". */
function moment(at: string, now = new Date()): string {
  const date = new Date(at);
  const day = date.toDateString() === now.toDateString() ? "Today" : date.toLocaleDateString("en-GB", { day: "numeric", month: "short", year: "numeric" });
  return `${day} ${date.toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit" })}`;
}

type SwitchesProps = { saml: SAMLSettings; onSaved: (saved: SAMLSettings) => void; onError: (error: Error) => void };

function Switches({ saml, onSaved, onError }: SwitchesProps) {
  const queryClient = useQueryClient();
  const change = useMutation({
    mutationFn: async (switches: { enabled: boolean; required: boolean }) =>
      (await paidApi.PUT("/api/v1/instance/saml/switches", { body: { ...switches, version: saml.version } })).data!,
    onSuccess: onSaved,
    onError: (error) => {
      onError(error);
      void queryClient.invalidateQueries({ queryKey: samlQuery.queryKey });
    },
  });
  // Turning off is always possible.
  const canTurnOn = saml.tested && saml.https && saml.license === "active";
  return (
    <Step title="3. Turn it on">
      <div className="flex flex-col gap-3.5 p-[18px] py-4">
        {change.isError && codeOf(change.error) !== "version_conflict" && <Alert title="Couldn't save">{change.error.message}</Alert>}
        <SwitchRow
          title="Show “Continue with SSO” on the sign-in page"
          description="People need a workspace invite the first time."
          checked={saml.enabled}
          disabled={!saml.enabled && !canTurnOn}
          busy={change.isPending}
          onChange={(enabled) => change.mutate({ enabled, required: enabled && saml.required })}
        />
        <SwitchRow
          title="Require SSO"
          description="Installation admins, and owners of workspaces that exist when you turn this on, can still sign in with their password."
          checked={saml.required}
          disabled={!saml.required && !canTurnOn}
          busy={change.isPending}
          onChange={(required) => change.mutate({ enabled: saml.enabled || required, required })}
        />
      </div>
    </Step>
  );
}

type SwitchRowProps = { title: string; description: string; checked: boolean; disabled: boolean; busy: boolean; onChange: (checked: boolean) => void };

function SwitchRow({ title, description, checked, disabled, busy, onChange }: SwitchRowProps) {
  const id = useId();
  return (
    <div className={`flex items-center justify-between gap-4 ${disabled ? "opacity-50" : ""}`}>
      <div className="flex min-w-0 flex-col gap-px leading-[18px]">
        <h3 className="text-[14px] font-medium">{title}</h3>
        <p id={id} className="text-[13px] text-muted-foreground">
          {description}
        </p>
      </div>
      <Switch label="" aria-label={title} aria-describedby={id} checked={checked} disabled={disabled || busy} onChange={(event) => onChange(event.target.checked)} />
    </div>
  );
}
