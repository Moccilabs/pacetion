import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { Integration, User, Workspace } from "../../api/client";
import { integrationsQuery } from "../../api/queries";
import { buttonClass } from "../../components/button";
import { Alert } from "../../components/feedback";
import { useAccessCheck } from "../members/table-parts";
import { SettingsPage } from "../settings/settings-page";

const services: Record<Integration["provider"], { name: string; description: string; to: "/$slug/settings/integrations/github" | "/$slug/settings/integrations/slack" }> = {
  github: { name: "GitHub", description: "Show pull requests on work items, and complete them on merge.", to: "/$slug/settings/integrations/github" },
  slack: { name: "Slack", description: "Send personal notifications as direct messages.", to: "/$slug/settings/integrations/slack" },
};

export function IntegrationsScreen({ user, workspace }: { user: User; workspace: Workspace }) {
  const { data, error } = useQuery(integrationsQuery(workspace.slug));
  useAccessCheck(error);
  return (
    <SettingsPage wide user={user} workspace={workspace} title="Integrations" description="Connect the tools your team already uses.">
      {error && !data && <Alert title="Couldn't load the integrations">{error.message}</Alert>}
      {data && (
        <ul aria-label="Integrations" className="grid gap-4 md:grid-cols-2">
          {data.map(({ provider, state }) => {
            // An older page may not know what a newer server can connect.
            if (!Object.hasOwn(services, provider)) return null;
            const { name, description, to } = services[provider];
            return (
              <li key={provider} className="flex flex-col items-start gap-3 rounded-lg border border-border bg-background p-[15px]">
                <div className="flex min-h-9 w-full items-center justify-between gap-3">
                  <h2 className="text-[15px] font-semibold">{name}</h2>
                  {state === "connected" && <span className="text-[12px] font-medium text-success">Connected</span>}
                  {state === "reconnect" && <span className="text-[12px] font-medium text-destructive">Reconnect needed</span>}
                </div>
                <p className="text-[13px] leading-[18px] text-muted-foreground">{description}</p>
                <Link
                  to={to}
                  params={{ slug: workspace.slug }}
                  aria-label={state === "draft" ? `Connect ${name}` : `Configure ${name}`}
                  className={buttonClass({ size: "small", variant: state === "draft" ? "default" : "outline" })}
                >
                  {state === "draft" ? "Connect" : "Configure"}
                </Link>
              </li>
            );
          })}
        </ul>
      )}
    </SettingsPage>
  );
}
