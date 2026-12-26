import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { api, ApiError } from "../api/client";
import { Button } from "../components/button";
import { Alert } from "../components/feedback";
import { hadDemo, rememberDemo } from "../demo";
import { AuthLayout } from "./auth-layout";

const start = { title: "Try Pacetion", description: "You get your own sample workspace, without signing up. It is deleted after 24 hours.", button: "Open the demo" };
const ended = { title: "Your demo has ended", description: "Demos are deleted after 24 hours. You can open a new one, or install Pacetion on your own server.", button: "Open a new demo" };
/** The server says for how long, and whether it is about everyone or only about this network. */
const full = (description: string) => ({ title: "All demos are in use", description, button: "Try again" });

const isLimit = (error: unknown) => error instanceof ApiError && (error.code === "demos_full" || error.code === "too_many_demos");

/** The front page of an installation in demo mode, for everyone without a demo of their own. */
export function DemoScreen() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [before] = useState(hadDemo);
  const [limit, setLimit] = useState<string>(); // stays while trying again
  const open = useMutation({
    mutationFn: async () => (await api.POST("/api/v1/demo", { body: { timezone: Intl.DateTimeFormat().resolvedOptions().timeZone } })).data!,
    onSuccess: ({ workspace_slug: slug, project }) => {
      rememberDemo();
      queryClient.clear();
      return navigate({ to: "/$slug/projects/$project/work-items", params: { slug, project }, search: { layout: "board" } });
    },
    onError: (error) => setLimit(isLimit(error) ? error.message : undefined),
  });
  const { title, description, button } = limit ? full(limit) : before ? ended : start;
  return (
    <AuthLayout title={title} description={description}>
      {open.error && !isLimit(open.error) && <Alert title="Couldn't open the demo">{open.error.message}</Alert>}
      <Button size="large" loading={open.isPending || open.isSuccess} onClick={() => open.mutate()}>
        {button}
      </Button>
      {/* The heading changes above the button, where a screen reader does not look again. */}
      <output className="sr-only">{!open.isPending && limit && `${title}. ${description}`}</output>
    </AuthLayout>
  );
}
