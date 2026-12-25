import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import type { User, Workspace } from "../../api/client";
import { importQuery } from "../../api/queries";
import { PageLoading } from "../../components/feedback";
import { useAccessCheck } from "../members/table-parts";
import { MapColumnsScreen } from "./map-columns";
import { PreviewScreen } from "./preview";
import { ResultScreen } from "./result";

type ScreenProps = { user: User; workspace: Workspace; id: string; preview: boolean };

/** Everything after the file. The state of the import on the server decides which step it is, so the page can be opened again. */
export function ImportScreen({ user, workspace, id, preview }: ScreenProps) {
  const { slug } = workspace;
  const navigate = useNavigate();
  const { data: current, error } = useQuery(importQuery(slug, id));
  const [notice, setNotice] = useState<string>();
  useAccessCheck(error);
  if (!current) return <PageLoading />;

  const { mapping } = current;
  if (!mapping) return <ResultScreen user={user} workspace={workspace} current={current} offline={error !== null} />;
  const show = (step?: "preview") => void navigate({ to: "/$slug/settings/import-export/$import", params: { slug, import: id }, search: step ? { step } : {} });
  if (preview && mapping.missing.length === 0) {
    return (
      <PreviewScreen
        user={user}
        workspace={workspace}
        current={current}
        onBack={(why) => {
          setNotice(why);
          show();
        }}
      />
    );
  }
  return (
    <MapColumnsScreen
      user={user}
      workspace={workspace}
      current={current}
      mapping={mapping}
      notice={notice}
      onContinue={() => {
        setNotice(undefined);
        show("preview");
      }}
    />
  );
}
