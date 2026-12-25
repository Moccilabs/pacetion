import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import { exportsQuery } from "../../api/queries";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Card } from "../settings/settings-page";

/** Makes a copy of the whole workspace. Its owners find it in the history below. */
export function ExportCard({ slug }: { slug: string }) {
  const queryClient = useQueryClient();
  const { data } = useInfiniteQuery(exportsQuery(slug));
  const running = data?.pages.some((page) => page.items.some((item) => item.state === "running")) ?? false;
  const start = useMutation({
    mutationFn: () => api.POST("/api/v1/workspaces/{slug}/exports", { params: { path: { slug } } }),
    // Also after a failure: another owner may have started one, or the user is no owner any more.
    onSettled: () => queryClient.invalidateQueries({ queryKey: exportsQuery(slug).queryKey }),
  });
  return (
    <Card title="Export" description="Download every project and work item, with the full history." divided>
      <div className="flex flex-col gap-4 p-5">
        {start.error && <Alert title="Couldn't start the export">{start.error.message}</Alert>}
        <div className="flex flex-wrap items-center justify-center gap-4 sm:flex-nowrap sm:justify-between">
          <p className="max-w-[520px] text-[13px] leading-5 text-muted-foreground">
            One ZIP file with CSV for spreadsheets and JSON for everything else. It also holds private projects, archived work items, comments and the email addresses of members. It can be downloaded for 7 days.
          </p>
          <Button loading={start.isPending} disabled={running} onClick={() => start.mutate()}>
            {running ? "Exporting…" : "Export workspace"}
          </Button>
        </div>
      </div>
    </Card>
  );
}
