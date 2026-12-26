import { BulbIcon, Mail01Icon, ReloadIcon } from "@hugeicons/core-free-icons";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api, type NotificationSettings, type User, type Workspace } from "../../api/client";
import { loadAgain } from "../../api/load-again";
import { notificationSettingsQuery } from "../../api/queries";
import { Button, Spinner } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Checkbox } from "../../components/field";
import { Icon } from "../../components/icon";
import { Switch } from "../../components/switch";
import { useToast } from "../../components/toast";
import { useAccessCheck } from "../members/table-parts";
import { Card, SettingsPage } from "./settings-page";

type Kind = NotificationSettings["kinds"][number]["kind"];
type Channel = "in_app" | "email";
/** One thing that the user turned on or off: emails as a whole, or one kind in one channel. */
type Choice = { on: boolean } & ({ kind: Kind; channel: Channel } | { kind?: never });

const kinds: Record<Kind, { title: string; description: string }> = {
  mention: { title: "Mentions", description: "Someone @mentions you" },
  assignment: { title: "Assigned to me", description: "A work item is assigned to you" },
  status: { title: "Status changes", description: "On items you follow" },
  comment: { title: "New comments", description: "On items you follow" },
  due_date: { title: "Due date reminders", description: "At 9:00 the day before something is due" },
  cycle: { title: "Cycle reminders", description: "At 9:00 the day before a cycle ends" },
};
const channels: Record<Channel, string> = { in_app: "In-app", email: "Email" };

const keyOf = (choice: Choice) => (choice.kind ? `${choice.kind} ${choice.channel}` : "email");

/** What the user hears about, and where. Without SMTP there is no email, and nothing about it here. */
export function NotificationsScreen({ user, workspace }: { user: User; workspace: Workspace }) {
  const query = useQuery(notificationSettingsQuery(workspace.slug));
  useAccessCheck(query.error);
  return (
    <SettingsPage
      user={user}
      workspace={workspace}
      title="Notifications"
      description="Choose what you hear about, and where. These settings only apply to you."
      aside={
        <p className="flex gap-3 rounded-lg border border-border p-4 text-[13px] leading-[19px] text-muted-foreground">
          <Icon icon={BulbIcon} className="shrink-0 text-warning" />
          Subscribe to a single work item on its page to get updates without changing these defaults.
        </p>
      }
    >
      {query.data ? (
        <Settings slug={workspace.slug} settings={query.data} />
      ) : query.error ? (
        <Alert
          title="Couldn't load your settings"
          action={
            <Button variant="outline" size="small" icon={ReloadIcon} onClick={() => void query.refetch()}>
              Try again
            </Button>
          }
        >
          {query.error.message}
        </Alert>
      ) : (
        <output aria-label="Loading" className="flex py-6 text-muted-foreground">
          <Spinner size={20} />
        </output>
      )}
    </SettingsPage>
  );
}

function Settings({ slug, settings: { email, kinds: chosen } }: { slug: string; settings: NotificationSettings }) {
  const { valueOf, choose } = useChoices(slug);
  const emails = email && valueOf({ on: email.enabled });
  const shown: Channel[] = email ? ["in_app", "email"] : ["in_app"];
  const column = "flex w-14 shrink-0 justify-center sm:w-21";
  return (
    <>
      {email && (
        <Card title="Delivery channels" description="Where notifications are sent.">
          <div className="px-4 pt-2.5 pb-4.5 sm:px-6">
            <div className="flex items-center gap-3.5 border-b border-border py-3.5">
              <span aria-hidden className="flex size-9 shrink-0 items-center justify-center rounded-[9px] bg-info-muted text-info">
                <Icon icon={Mail01Icon} size={18} />
              </span>
              <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="text-[14px] font-medium">Email</span>
                <span className="text-[13px] break-words text-muted-foreground">{email.address}</span>
              </span>
              <Switch label="Send emails" hideLabel checked={emails!} onChange={(event) => choose({ on: event.target.checked })} />
            </div>
          </div>
        </Card>
      )}
      <Card title="Notify me about" description={`${email ? "Pick a channel for each event." : "Pick the events that show in your inbox."} Mentions always show in your inbox.`}>
        <div className="px-4 pt-2.5 pb-4.5 sm:px-6">
          <div aria-hidden className="flex h-10 items-center border-b border-border text-[12px] font-medium text-muted-foreground">
            <span className="flex-1">Event</span>
            {shown.map((channel) => (
              <span key={channel} className={column}>
                {channels[channel]}
              </span>
            ))}
          </div>
          {chosen.map((its) => {
            const { kind } = its;
            // An older page may not know what a newer server sends.
            if (!Object.hasOwn(kinds, kind)) return null;
            const { title, description } = kinds[kind];
            return (
              <fieldset key={kind} aria-label={title} className="flex min-h-14 items-center border-b border-border py-2">
                <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <span className="text-[14px] leading-[17px] font-medium">{title}</span>
                  <span className="text-[12px] leading-[15px] text-muted-foreground">{description}</span>
                </span>
                {shown.map((channel) => (
                  <span key={channel} className={column}>
                    <Checkbox
                      label={`${title}: ${channels[channel]}`}
                      hideLabel
                      checked={valueOf({ kind, channel, on: its[channel] ?? false })}
                      // With emails off as a whole, the choices stay visible for when they are back.
                      disabled={channel === "in_app" ? kind === "mention" : !emails}
                      onChange={(event) => choose({ kind, channel, on: event.target.checked })}
                    />
                  </span>
                ))}
              </fieldset>
            );
          })}
        </div>
      </Card>
    </>
  );
}

/** Saves each choice at once. The page shows it from the first moment, and what applies if that fails. */
function useChoices(slug: string) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [picked, setPicked] = useState<Record<string, Choice>>({}); // until they are saved
  const query = notificationSettingsQuery(slug);
  const scope = `notification-settings-${slug}`;
  const save = useMutation({
    scope: { id: scope },
    mutationKey: [scope],
    mutationFn: async ({ on, ...what }: Choice) => {
      const body = what.kind ? { kinds: [{ kind: what.kind, [what.channel]: on }] } : { email_enabled: on };
      return (await api.PATCH("/api/v1/workspaces/{slug}/notification-settings", { params: { path: { slug } }, body })).data!;
    },
    onSuccess: async (saved) => {
      // What is being loaded may be from before this change.
      await queryClient.cancelQueries(query);
      queryClient.setQueryData(query.queryKey, saved);
    },
    onError: (error) => toast({ failed: true, topic: "notification-settings", title: "Couldn't save your choice", description: error.message }),
    onSettled: (_saved, _error, choice) => {
      setPicked((all) => (all[keyOf(choice)] === choice ? Object.fromEntries(Object.entries(all).filter(([key]) => key !== keyOf(choice))) : all));
      // The last one, for what another tab changed meanwhile.
      if (queryClient.isMutating({ mutationKey: [scope] }) === 1) void loadAgain(queryClient, query.queryKey);
    },
  });
  return {
    /** What the page shows for a choice, given what is stored. */
    valueOf: (stored: Choice) => (picked[keyOf(stored)] ?? stored).on,
    choose: (choice: Choice) => {
      setPicked((all) => ({ ...all, [keyOf(choice)]: choice }));
      save.mutate(choice);
    },
  };
}
