import { useMutation } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { api, ApiError, type Subscriber } from "../api/client";
import { Button, buttonClass } from "../components/button";
import { Alert } from "../components/feedback";
import { AuthLayout } from "./auth-layout";

/** What the emails are about, and when they come. */
const kinds: Record<Subscriber["kinds"][number], { name: string; when: string }> = {
  mention: { name: "mentions", when: "someone mentions you" },
  assignment: { name: "assignments", when: "someone assigns you a work item" },
  status: { name: "status changes", when: "the status of an item you follow changes" },
  comment: { name: "comments", when: "someone comments on an item you follow" },
  due_date: { name: "due dates", when: "a work item is due the next day" },
  cycle: { name: "cycle reminders", when: "a cycle ends the next day" },
};

const list = new Intl.ListFormat("en-GB", { type: "conjunction" });

/**
 * Turns the emails off that a link in one of them names, for whoever has it: nobody needs to sign in.
 * It asks first, because mail scanners open links. `link` is null when it does not work.
 */
export function UnsubscribeScreen({ token, link }: { token: string; link: Subscriber | null }) {
  const stop = useMutation({ mutationFn: async () => (await api.POST("/api/v1/unsubscribe", { body: { token } })).data! });
  const subscriber = stop.data ?? link;

  if (!subscriber || (stop.error instanceof ApiError && stop.error.code === "unsubscribe_invalid")) {
    return (
      <AuthLayout title="This link doesn't work" description="Open the one in the email again, or change what you get under Settings, Notifications.">
        <OpenPacetion />
      </AuthLayout>
    );
  }
  const { email, workspace_name: workspace, workspace_slug: slug, in_inbox: inInbox } = subscriber;
  // An older page may not know what a newer server sends.
  const its = subscriber.kinds.flatMap((kind) => (Object.hasOwn(kinds, kind) ? kinds[kind] : []));
  const names = list.format(its.map(({ name }) => name)) || "notifications";
  if (subscriber.stopped) {
    return (
      <AuthLayout title="These emails are off" description={`You won't get emails about ${names} in ${workspace} any more. You can turn them on again under Settings, Notifications.`}>
        <OpenPacetion />
      </AuthLayout>
    );
  }
  const [only] = its;
  const what = its.length === 1 && only ? `when ${only.when}` : `about ${names}`;
  const rest = inInbox ? ` ${names[0]!.toUpperCase()}${names.slice(1)} still show up in your inbox.` : "";
  return (
    <AuthLayout title={`Stop emails about ${names}?`} description={`${email} will get no more emails ${what} in ${workspace}.${rest}`}>
      <div className="flex flex-col gap-2">
        {stop.isError && <Alert title="Couldn't stop these emails">{stop.error.message}</Alert>}
        <Button size="large" loading={stop.isPending} onClick={() => stop.mutate()}>
          Stop these emails
        </Button>
        <Link to="/$slug/settings/notifications" params={{ slug }} className={buttonClass({ variant: "ghost", size: "large" })}>
          Choose what I get
        </Link>
      </div>
    </AuthLayout>
  );
}

const OpenPacetion = () => (
  <Link to="/" className={buttonClass({ size: "large" })}>
    Open Pacetion
  </Link>
);
