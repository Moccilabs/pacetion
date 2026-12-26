import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { User, Workspace } from "../../api/client";
import { integrationsQuery } from "../../api/queries";
import { buttonClass } from "../../components/button";
import { Alert } from "../../components/feedback";
import { useAccessCheck } from "../members/table-parts";
import { SettingsPage } from "../settings/settings-page";

export function IntegrationsScreen({ user, workspace }: { user: User; workspace: Workspace }) {
  const { data, error } = useQuery(integrationsQuery(workspace.slug));
  useAccessCheck(error);
  return (
    <SettingsPage wide user={user} workspace={workspace} title="Integrations" description="Connect the tools your team already uses.">
      {error && !data && <Alert title="Couldn't load the integrations">{error.message}</Alert>}
      {data && (
        <ul aria-label="Integrations" className="grid gap-4 md:grid-cols-2">
          {data.map(({ provider, state }) => (
            <li key={provider} className="flex flex-col items-start gap-3 rounded-lg border border-border bg-background p-[15px]">
              <div className="flex min-h-9 w-full items-center justify-between gap-3">
                <h2 className="text-[15px] font-semibold">GitHub</h2>
                {state === "connected" && <span className="text-[12px] font-medium text-success">Connected</span>}
                {state === "reconnect" && <span className="text-[12px] font-medium text-destructive">Reconnect needed</span>}
              </div>
              <p className="text-[13px] leading-[18px] text-muted-foreground">Show pull requests on work items, and complete them on merge.</p>
              <Link
                to="/$slug/settings/integrations/github"
                params={{ slug: workspace.slug }}
                aria-label={state === "draft" ? "Connect GitHub" : "Configure GitHub"}
                className={buttonClass({ size: "small", variant: state === "draft" ? "default" : "outline" })}
              >
                {state === "draft" ? "Connect" : "Configure"}
              </Link>
            </li>
          ))}
        </ul>
      )}
    </SettingsPage>
  );
}
