import type { ReactNode } from "react";
import { Button } from "../../components/button";
import { Notice } from "../../components/feedback";

type ConflictNoticeProps = { title: string; children: ReactNode; loading: boolean; onLoad: () => void };

/** Someone else was faster. The user's changes stay until they ask for the newer version (INV-5). */
export function ConflictNotice({ title, children, loading, onLoad }: ConflictNoticeProps) {
  return (
    <Notice
      title={title}
      action={
        <Button variant="outline" size="small" loading={loading} onClick={onLoad}>
          Load latest
        </Button>
      }
    >
      {children}
    </Notice>
  );
}
