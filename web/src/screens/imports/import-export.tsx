import { FileAddIcon } from "@hugeicons/core-free-icons";
import { Link } from "@tanstack/react-router";
import type { User, Workspace } from "../../api/client";
import { buttonClass } from "../../components/button";
import { Icon } from "../../components/icon";
import { can } from "../../roles";
import { Card, SettingsPage } from "../settings/settings-page";
import { ExportCard } from "./export-card";
import { History } from "./history";

export function ImportExportScreen({ user, workspace }: { user: User; workspace: Workspace }) {
  const { slug } = workspace;
  const exports = can(workspace, "workspace.export");
  return (
    <SettingsPage
      user={user}
      workspace={workspace}
      title="Import & export"
      description={exports ? "Bring work in from other tools, or take a full copy out." : "Bring work in from other tools."}
      aside={<p className="rounded-lg border border-border p-4 text-[13px] leading-5 text-muted-foreground">{exports ? "Large imports and exports run" : "Large imports run"} in the background. You can leave the page meanwhile.</p>}
    >
      <Card title="Import" description="Map fields before anything is created — nothing is overwritten." divided>
        <div className="grid gap-3 p-5 sm:grid-cols-2">
          <div className="flex flex-col items-start gap-3 rounded-lg border border-border p-3.5">
            <div className="flex items-center gap-2.5">
              <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-tile-gray text-on-brand">
                <Icon icon={FileAddIcon} />
              </span>
              <div className="flex flex-col gap-0.5">
                <h3 className="text-[14px] font-semibold">CSV</h3>
                <p className="text-[12px] text-muted-foreground">Any spreadsheet export</p>
              </div>
            </div>
            <Link to="/$slug/settings/import-export/csv" params={{ slug }} className={`${buttonClass({ variant: "outline" })} h-8!`}>
              Start import
            </Link>
          </div>
        </div>
      </Card>
      {exports && <ExportCard slug={slug} />}
      <History user={user} workspace={workspace} />
    </SettingsPage>
  );
}
