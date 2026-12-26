import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { type FormEvent, type ReactNode, useEffect, useEffectEvent, useRef, useState } from "react";
import { api, type GitHub, type User, type Workspace } from "../../api/client";
import { gitHubQuery, integrationsKey } from "../../api/queries";
import { Button } from "../../components/button";
import { CopyField } from "../../components/copy";
import { Alert } from "../../components/feedback";
import { TextAreaField, TextField } from "../../components/field";
import { Modal, ModalActions } from "../../components/modal";
import { useToast } from "../../components/toast";
import { required, useFieldErrors } from "../../form";
import { leave } from "../../leave";
import { useAccessCheck } from "../members/table-parts";
import { SettingsPage } from "../settings/settings-page";
import { codeOf } from "../settings/use-workspace-settings";
import { dayOf, fullDate } from "../work-items/view";
import { Deliveries, Repositories, StatusChanges } from "./github-connected";

/** What GitHub adds to the address when it sends somebody back. */
export type Returned = { installation_id?: number; state?: string; setup_action?: "request" };

export function parseReturn({ installation_id: id, state, setup_action: action }: Record<string, unknown>): Returned {
  return {
    ...(typeof id === "number" && Number.isSafeInteger(id) && id > 0 && { installation_id: id }),
    ...((typeof state === "string" || typeof state === "number") && { state: String(state).slice(0, 500) }),
    ...(action === "request" && { setup_action: action }),
  };
}

type PageProps = { user: User; workspace: Workspace; returned: Returned };

export function GitHubScreen({ user, workspace, returned }: PageProps) {
  const { slug } = workspace;
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const toast = useToast();
  const { data: github, error } = useQuery(gitHubQuery(slug));
  useAccessCheck(error);
  const [isReplacing, setReplacing] = useState(false);
  const [waitsForOwner] = useState(returned.setup_action === "request" && returned.installation_id === undefined);

  const finish = useMutation({
    mutationFn: async ({ installation_id = 0, state }: Returned) =>
      (await api.POST("/api/v1/workspaces/{slug}/integrations/github/installation", { params: { path: { slug } }, body: { installation_id, ...(state && { state }) } })).data!,
    onSuccess: async (connected) => {
      queryClient.setQueryData(gitHubQuery(slug).queryKey, connected);
      await queryClient.invalidateQueries({ queryKey: integrationsKey(slug) });
    },
  });
  const comeBack = useEffectEvent(() => {
    if (returned.installation_id !== undefined) finish.mutate(returned);
    // Whoever loads the page again does not install again.
    if (Object.keys(returned).length > 0) void navigate({ to: "/$slug/settings/integrations/github", params: { slug }, search: {}, replace: true });
  });
  const cameBack = useRef(false);
  useEffect(() => {
    if (!cameBack.current) comeBack();
    cameBack.current = true;
  }, []);

  const isConnected = github?.state === "connected";
  const showsForm = github && !finish.isPending && (!isConnected || isReplacing);
  return (
    <SettingsPage
      user={user}
      workspace={workspace}
      title="GitHub"
      description={isConnected ? connectedTo(github, user.timezone) : "Link pull requests and let merges complete work items."}
      aside={
        github?.state === "draft" && github.secrets !== "saved" && !github.problem ? (
          <WhatItDoes />
        ) : (
          github && <Connection slug={slug} github={github} isReplacing={isReplacing} onReplace={() => setReplacing(true)} />
        )
      }
    >
      {error && !github && <Alert title="Couldn't load the connection">{error.message}</Alert>}
      {finish.isPending && (
        <output className="text-[13px] text-muted-foreground">Finishing the connection with GitHub…</output>
      )}
      {finish.isError && (
        <Alert
          title="GitHub isn't connected yet"
          action={
            codeOf(finish.error) !== "github_state_refused" &&
            codeOf(finish.error) !== "github_installation_missing" && (
              <Button variant="outline" size="small" onClick={() => finish.mutate(finish.variables)}>
                Try again
              </Button>
            )
          }
        >
          {finish.error.message}
        </Alert>
      )}
      {waitsForOwner && !isConnected && (
        <Alert title="An owner has to approve the app">GitHub has asked the owners of the organization. When one of them has installed the app, save its details here again.</Alert>
      )}
      {github?.problem && !isReplacing && <Problem problem={github.problem} />}
      {showsForm && (
        <Connect
          // Another connection is another address, which GitHub has to get.
          key={github.webhook_url}
          slug={slug}
          github={github}
          onCancel={isReplacing ? () => setReplacing(false) : undefined}
          onSaved={() => {
            setReplacing(false);
            toast({ title: "Secrets saved", description: "GitHub accepts the app." });
          }}
        />
      )}
      {github && github.state !== "draft" && !isReplacing && (
        <>
          <Repositories slug={slug} github={github} />
          <StatusChanges slug={slug} />
          <Deliveries slug={slug} />
        </>
      )}
    </SettingsPage>
  );
}

function connectedTo({ account, connected_by: by, connected_at: at }: GitHub, timezone: string): string {
  return `Connected to ${account}${by && ` by ${by}`}${at ? ` · ${fullDate(dayOf(at, timezone))}` : ""}`;
}

const problems: Record<NonNullable<GitHub["problem"]>, string> = {
  secrets_unreadable: "This server has another PACETION_SECRET_KEY than when the key and the secret were saved, so it can't read them. Enter them again.",
  credentials_refused: "GitHub no longer accepts the private key. Generate a new one on the page of your app, and enter it here.",
  installation_gone: "The app is no longer installed, or it is suspended. Enter its details again to install it.",
};

const Problem = ({ problem }: { problem: NonNullable<GitHub["problem"]> }) => <Alert title="Connect again">{problems[problem]}</Alert>;

const panel = "flex flex-col gap-2 rounded-lg border border-border bg-card p-4 text-[13px] leading-[18px]";

const WhatItDoes = () => (
  <section aria-label="What it does" className={panel}>
    <h2 className="font-semibold">What it does</h2>
    <p>Shows pull requests on work items</p>
    <p>Merging completes the work item</p>
  </section>
);

type ConnectionProps = { slug: string; github: GitHub; isReplacing: boolean; onReplace: () => void };

function Connection({ slug, github, isReplacing, onReplace }: ConnectionProps) {
  const [isLeaving, setLeaving] = useState(false);
  const row = "flex items-center justify-between gap-3";
  return (
    <section aria-label="Connection" className={panel}>
      <h2 className="font-semibold">Connection</h2>
      <p className={row}>
        App ID <span className="font-semibold">{github.app_id}</span>
      </p>
      <p className={row}>
        Key and secret <span className="font-semibold">{github.secrets === "saved" ? "Saved" : "Missing"}</span>
      </p>
      {github.state === "connected" && !isReplacing && (
        <Button variant="outline" size="small" className="self-start" onClick={onReplace}>
          Replace secrets
        </Button>
      )}
      <Button variant="destructiveOutline" size="small" className="self-start" onClick={() => setLeaving(true)}>
        Disconnect
      </Button>
      {isLeaving && <Disconnect slug={slug} onClose={() => setLeaving(false)} />}
    </section>
  );
}

function Disconnect({ slug, onClose }: { slug: string; onClose: () => void }) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const disconnect = useMutation({
    mutationFn: () => api.DELETE("/api/v1/workspaces/{slug}/integrations/github", { params: { path: { slug } } }),
    onSuccess: async () => {
      // This page would make a new connection when it looks again.
      await navigate({ to: "/$slug/settings/integrations", params: { slug } });
      queryClient.removeQueries({ queryKey: integrationsKey(slug, "github") });
      await queryClient.invalidateQueries({ queryKey: integrationsKey(slug) });
    },
  });
  return (
    <Modal title="Disconnect GitHub?" description="New pull requests are no longer linked, and merges no longer complete work items." onClose={onClose}>
      {disconnect.isError && <Alert title="Couldn't disconnect GitHub">{disconnect.error.message}</Alert>}
      <p className="text-[13px] leading-5">Pull requests that are already linked stay on their work items. The saved key and secret are deleted.</p>
      <ModalActions>
        <Button variant="outline" onClick={onClose}>
          Cancel
        </Button>
        <Button loading={disconnect.isPending} onClick={() => disconnect.mutate()}>
          Disconnect
        </Button>
      </ModalActions>
    </Modal>
  );
}

function Step({ title, description, children }: { title: string; description: string; children: ReactNode }) {
  return (
    <section aria-label={title} className="overflow-hidden rounded-lg border border-border bg-card">
      <div className="flex min-h-16 flex-col justify-center gap-0.5 border-b border-border px-[18px] py-3">
        <h2 className="text-[14px] font-semibold">{title}</h2>
        <p className="text-[13px] text-muted-foreground">{description}</p>
      </div>
      {children}
    </section>
  );
}

type ConnectProps = { slug: string; github: GitHub; onCancel: (() => void) | undefined; onSaved: () => void };

function Connect({ slug, github, onCancel, onSaved }: ConnectProps) {
  const queryClient = useQueryClient();
  const [draft, setDraft] = useState({ app_id: github.app_id, webhook_secret: "", private_key: "" });
  // What the form is based on. It only moves after a message that somebody else has changed it (INV-5).
  const [version, setVersion] = useState(github.version);
  const save = useMutation({
    mutationFn: async () => (await api.PUT("/api/v1/workspaces/{slug}/integrations/github/app", { params: { path: { slug } }, body: { ...draft, version } })).data!,
    onSuccess: async ({ connection, install_url: next }) => {
      if (next) {
        leave(next);
        return;
      }
      queryClient.setQueryData(gitHubQuery(slug).queryKey, connection);
      onSaved();
      await queryClient.invalidateQueries({ queryKey: integrationsKey(slug) });
    },
    onError: async (error) => {
      if (codeOf(error) !== "version_conflict") return;
      setVersion((await queryClient.fetchQuery({ ...gitHubQuery(slug), staleTime: 0 })).version);
    },
  });
  const { errors, formError, check, clear } = useFieldErrors(save.error);
  useAccessCheck(save.error);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    const found = required(draft, {
      app_id: "Enter the App ID from the page of your app.",
      webhook_secret: "Enter the secret that you gave GitHub.",
      private_key: "Paste the private key that GitHub generated.",
    });
    if (check(event, found)) save.mutate();
  };
  const field = (name: keyof typeof draft) => ({
    name,
    value: draft[name],
    error: errors[name],
    autoComplete: "off",
    autoCapitalize: "none",
    spellCheck: false,
    onChange: (event: { target: { value: string } }) => {
      setDraft({ ...draft, [name]: event.target.value });
      clear(name);
    },
  });
  // The page of GitHub opens next. Whoever clicks twice would get there twice.
  const isLeaving = save.isSuccess && Boolean(save.data.install_url);

  return (
    <>
      <Step title="1. Create a GitHub App" description="Your installation uses its own app, so no data passes through us.">
        <div className="flex flex-col gap-3.5 p-[18px] pt-4">
          <CopyField label="Webhook URL" value={github.webhook_url} />
          <CopyField label="Setup URL" value={github.setup_url} />
          <p className="text-[13px] leading-[18px] text-muted-foreground">
            Permissions: pull requests and metadata, read only. Events: pull request. Below the Setup URL, turn on “Redirect on update”.
          </p>
        </div>
      </Step>
      <Step title="2. Enter its details" description="Secrets are stored encrypted and never shown again.">
        <form noValidate onSubmit={submit}>
          <div className="flex flex-col gap-3.5 p-[18px] pt-4">
            {formError && <Alert title="Your changes aren't saved">{formError.message}</Alert>}
            <div className="flex flex-col gap-3.5 sm:flex-row sm:gap-3">
              <TextField label="App ID" inputMode="numeric" maxLength={18} {...field("app_id")} />
              <TextField label="Webhook secret" type="password" maxLength={1000} {...field("webhook_secret")} autoComplete="new-password" />
            </div>
            <TextAreaField label="Private key" size="large" maxLength={20_000} placeholder="-----BEGIN RSA PRIVATE KEY-----" {...field("private_key")} />
          </div>
          <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border bg-sidebar px-[18px] py-3 text-[13px]">
            <p className="min-w-0 flex-1 basis-48 text-muted-foreground">
              {github.state === "connected" ? "The repositories and their projects stay as they are." : "Next, GitHub asks which repositories to share."}
            </p>
            <div className="flex gap-2">
              {onCancel && (
                <Button variant="outline" size="small" onClick={onCancel}>
                  Cancel
                </Button>
              )}
              <Button type="submit" size="small" loading={save.isPending || isLeaving}>
                {github.state === "draft" ? "Save and install" : github.state === "connected" ? "Save" : "Connect again"}
              </Button>
            </div>
          </div>
        </form>
      </Step>
    </>
  );
}
