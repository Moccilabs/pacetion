import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { api, type Slack, type SlackPerson, type User, type Workspace } from "../../api/client";
import { instanceQuery, integrationsKey, slackPeopleQuery, slackQuery } from "../../api/queries";
import { Avatar } from "../../components/avatar";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { TextField } from "../../components/field";
import { Modal, ModalActions } from "../../components/modal";
import { useToast } from "../../components/toast";
import { required, useFieldErrors } from "../../form";
import { connectedTo } from "../../integrations";
import { useAccessCheck } from "../members/table-parts";
import { ListCard, ListMessage } from "../settings/list-card";
import { SettingsPage } from "../settings/settings-page";
import { codeOf } from "../settings/use-workspace-settings";
import { panel, Step } from "./step";

export function SlackScreen({ user, workspace }: { user: User; workspace: Workspace }) {
  const { slug } = workspace;
  const { data: slack, error } = useQuery(slackQuery(slug));
  useAccessCheck(error);
  return (
    <SettingsPage
      user={user}
      workspace={workspace}
      title="Slack"
      description="Send personal notifications as direct messages."
      aside={
        <div className="flex flex-col gap-4">
          <section aria-label="Who gets what" className={panel}>
            <h2 className="font-semibold">Who gets what</h2>
            <p>
              Each person chooses in{" "}
              <Link to="/$slug/settings/notifications" params={{ slug }} className="underline-offset-2 hover:underline">
                Notifications
              </Link>
            </p>
          </section>
          {slack && slack.state !== "draft" && <Leave slug={slug} />}
        </div>
      }
    >
      {error && !slack && <Alert title="Couldn't load the connection">{error.message}</Alert>}
      {slack?.problem && <Problem slack={slack} timezone={user.timezone} />}
      {slack && <Connect slug={slug} slack={slack} timezone={user.timezone} />}
      {slack && slack.state !== "draft" && (
        <>
          <People slug={slug} slack={slack} />
          <Test slug={slug} />
        </>
      )}
    </SettingsPage>
  );
}

const problems: Record<NonNullable<Slack["problem"]>, { title: string; what: string }> = {
  token_refused: { title: "Slack no longer accepts the token", what: "Paste a new bot token to connect again." },
  permission_missing: { title: "The Slack app has lost a permission", what: "Add it to the app, install the app again, and paste its bot token." },
  secrets_unreadable: { title: "This server can't read the token", what: "It has another PACETION_SECRET_KEY than when the token was saved. Paste the bot token to connect again." },
};

/** Without a timezone that this browser knows, in the one of the browser. */
function dayAndTime(at: string, timezone: string): string {
  const format = (timeZone?: string) => new Intl.DateTimeFormat("en-GB", { timeZone, day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" }).format(new Date(at));
  try {
    return format(timezone);
  } catch {
    return format();
  }
}

function Problem({ slack: { problem, problem_since: since }, timezone }: { slack: Slack; timezone: string }) {
  const sendsEmail = useQuery(instanceQuery).data?.features.includes("email");
  if (!problem) return null;
  const { title, what } = problems[problem];
  const at = since && dayAndTime(since, timezone);
  return (
    <div role="alert" className="flex flex-col gap-2 rounded-lg border border-warning-border bg-warning-muted p-[13px]">
      <p className="text-[13px] leading-4 font-semibold text-warning">{title}</p>
      <p className="text-[12px] leading-[15px]">
        Nobody gets notifications in Slack{at && ` since ${at}`}. The inbox {sendsEmail ? "and email still work" : "still works"}. {what}
      </p>
    </div>
  );
}

function footerOf(slack: Slack, timezone: string): string {
  if (slack.state === "draft") return "Pacetion checks the token before it saves it.";
  if (slack.state === "connected") return connectedTo(slack, timezone);
  return `Was connected to ${slack.account}${slack.connected_by && ` by ${slack.connected_by}`}`;
}

/** What a form is based on. The version alone does not tell a connection from the one before it. */
const seenIn = ({ version, connection_id }: Slack) => ({ version, ...(connection_id && { connection_id }) });

function Connect({ slug, slack, timezone }: { slug: string; slack: Slack; timezone: string }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [token, setToken] = useState("");
  // What the form is based on. It only moves after a message that somebody else has changed it (INV-5).
  const [seen, setSeen] = useState(seenIn(slack));
  const isNew = slack.state === "draft";
  const save = useMutation({
    mutationFn: async () => (await api.PUT("/api/v1/workspaces/{slug}/integrations/slack", { params: { path: { slug } }, body: { bot_token: token, ...seen } })).data!,
    onSuccess: async (connected) => {
      queryClient.setQueryData(slackQuery(slug).queryKey, connected);
      setToken("");
      setSeen(seenIn(connected));
      toast({ title: "Slack is connected", description: `Messages come from your app in ${connected.account}.` });
      await queryClient.invalidateQueries({ queryKey: integrationsKey(slug) });
    },
    onError: async (error) => {
      if (codeOf(error) !== "version_conflict") return;
      setSeen(seenIn(await queryClient.fetchQuery({ ...slackQuery(slug), staleTime: 0 })));
    },
  });
  const { errors, formError, check, clear } = useFieldErrors(save.error);
  useAccessCheck(save.error);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (check(event, required({ bot_token: token }, { bot_token: isNew ? "Paste the bot token of your app." : "Paste the new bot token." }))) save.mutate();
  };
  return (
    <Step title="Connection" description="Create a Slack app for your workspace and paste its bot token.">
      <form noValidate onSubmit={submit}>
        <div className="flex flex-col gap-4 px-[18px] pt-[18px] pb-[17px]">
          {formError && <Alert title="The token isn't saved">{formError.message}</Alert>}
          {isNew && <p className="text-[13px] leading-4 text-muted-foreground">Permissions: chat:write, im:write, users:read, users:read.email.</p>}
          <TextField
            label="Bot token"
            name="bot_token"
            type="password"
            maxLength={1000}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            // Nobody can read the token again. The dots stand for one that is saved.
            placeholder={isNew ? "xoxb-..." : "•".repeat(20)}
            help={isNew ? "Stored encrypted and never shown again." : undefined}
            error={errors.bot_token}
            value={token}
            onChange={(event) => {
              setToken(event.target.value);
              clear("bot_token");
            }}
          />
        </div>
        <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border bg-sidebar px-[18px] py-3 text-[13px]">
          <p className="min-w-0 flex-1 basis-48 break-words text-muted-foreground">{footerOf(slack, timezone)}</p>
          <Button type="submit" size="small" loading={save.isPending}>
            {isNew ? "Connect" : "Save"}
          </Button>
        </div>
      </form>
    </Step>
  );
}

const states: Record<SlackPerson["state"], string> = { matched: "Matched", missing: "Not in Slack", waiting: "Looking up…" };

function People({ slug, slack }: { slug: string; slack: Slack }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const { data, error, hasNextPage, isFetchingNextPage, fetchNextPage } = useInfiniteQuery(slackPeopleQuery(slug, slack.is_matched));
  const people = data?.pages.flatMap((page) => page.items) ?? [];
  const match = useMutation({
    mutationFn: async () => (await api.POST("/api/v1/workspaces/{slug}/integrations/slack/match", { params: { path: { slug } } })).data!,
    onSuccess: (matching) => queryClient.setQueryData(slackQuery(slug).queryKey, matching),
    onError: ({ message }) => toast({ failed: true, title: "Couldn't match people again", description: message }),
    onSettled: () => queryClient.invalidateQueries({ queryKey: integrationsKey(slug) }),
  });
  return (
    <ListCard
      title="People"
      description="Matched by email address."
      action={
        <Button variant="outline" size="small" className="shrink-0" loading={match.isPending || (slack.state === "connected" && !slack.is_matched)} onClick={() => match.mutate()}>
          Match again
        </Button>
      }
    >
      {error && !data && <ListMessage>{error.message}</ListMessage>}
      <ul aria-label="People">
        {people.map(({ user_id: id, name, email, state }) => (
          <li key={id} className="flex min-h-14 items-center gap-3 border-t border-border px-[18px] py-2">
            <Avatar id={id} name={name} size={22} />
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <p className="text-[13px] leading-4 font-medium break-words">{name}</p>
              <p className="text-[12px] leading-4 break-words text-muted-foreground">{email}</p>
            </div>
            <span className={`shrink-0 text-[13px] ${state === "matched" ? "text-success" : "text-muted-foreground"}`}>{states[state]}</span>
          </li>
        ))}
      </ul>
      {hasNextPage && (
        <div className="border-t border-border px-[18px] py-3">
          <Button variant="outline" size="small" loading={isFetchingNextPage} onClick={() => void fetchNextPage()}>
            Show more
          </Button>
        </div>
      )}
    </ListCard>
  );
}

function Test({ slug }: { slug: string }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const send = useMutation({
    mutationFn: () => api.POST("/api/v1/workspaces/{slug}/integrations/slack/test", { params: { path: { slug } } }),
    onSuccess: () => toast({ title: "Test message sent", description: "It is in your direct messages in Slack." }),
    onError: (error) => toast({ failed: true, title: "Couldn't send the test message", description: error.message }),
    // Slack may have said that it no longer accepts the token, or that it knows this person now.
    onSettled: () => queryClient.invalidateQueries({ queryKey: integrationsKey(slug) }),
  });
  return (
    <Step title="Test" description="Sends one direct message to you.">
      <div className="p-[17px]">
        <Button variant="outline" size="small" loading={send.isPending} onClick={() => send.mutate()}>
          Send a test message
        </Button>
      </div>
    </Step>
  );
}

function Leave({ slug }: { slug: string }) {
  const [isLeaving, setLeaving] = useState(false);
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const disconnect = useMutation({
    mutationFn: () => api.DELETE("/api/v1/workspaces/{slug}/integrations/slack", { params: { path: { slug } } }),
    onSuccess: async () => {
      await navigate({ to: "/$slug/settings/integrations", params: { slug } });
      queryClient.removeQueries({ queryKey: integrationsKey(slug, "slack") });
      await queryClient.invalidateQueries({ queryKey: integrationsKey(slug) });
    },
  });
  return (
    <section aria-label="Disconnect" className={panel}>
      <h2 className="font-semibold">Disconnect</h2>
      <p>Deletes the token. Notifications stay in the inbox.</p>
      <Button variant="destructiveOutline" size="small" className="self-start" onClick={() => setLeaving(true)}>
        Disconnect
      </Button>
      {isLeaving && (
        <Modal title="Disconnect Slack?" description="Nobody gets notifications in Slack any more. The inbox stays as it is." onClose={() => setLeaving(false)}>
          {disconnect.isError && <Alert title="Couldn't disconnect Slack">{disconnect.error.message}</Alert>}
          <p className="text-[13px] leading-5">The saved token is deleted, and messages that still wait are not sent. What each person has chosen is kept for the next connection.</p>
          <ModalActions>
            <Button variant="outline" onClick={() => setLeaving(false)}>
              Cancel
            </Button>
            <Button loading={disconnect.isPending} onClick={() => disconnect.mutate()}>
              Disconnect
            </Button>
          </ModalActions>
        </Modal>
      )}
    </section>
  );
}
