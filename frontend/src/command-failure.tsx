import { useId, useRef, useState, useSyncExternalStore } from "react";
import { CircleAlert, FileText, Pencil, X } from "lucide-react";
import { Button } from "@/renderer/components/ui/button";
import { ActionMenu, ActionMenuItem } from "@/renderer/components/ui/action-menu";
import { dismissFailureNotice, isFailureDismissed, subscribeFailureNotices } from "./models/failure-notices";
import type { Run } from "./model";
import type { Messages } from "./messages";

export function CommandFailure({ error, run, commandId, name, m, onEdit, onOutput }: {
  error?: string;
  run?: Run;
  commandId?: string;
  name?: string;
  m: Messages;
  onEdit?: () => void;
  onOutput?: () => void;
}) {
  const fallbackId = useId();
  const [saving, setSaving] = useState(false);
  const [saveFailed, setSaveFailed] = useState(false);
  const returnFocus = useRef<HTMLElement | null>(null);
  const noticeRunId = error ? undefined : run?.id;
  const noticeCommandId = commandId ?? run?.commandId ?? fallbackId;
  const dismissed = useSyncExternalStore(subscribeFailureNotices,
    () => isFailureDismissed(noticeRunId, noticeCommandId));
  error ??= run?.error;
  if (dismissed || (!error && run?.status !== "failed")) return null;
  const message = [name, error ? m[error as keyof Messages] ?? m.startFailed : m.failed,
    !error && run?.exitCode !== undefined ? `${m.exitCode} ${run.exitCode}` : undefined].filter(Boolean).join(" · ");
  return (
    <ActionMenu label={message} className="w-72"
      onOpenChange={(_, trigger) => {
        const row = trigger?.closest("[data-project-id], [data-command-container]");
        returnFocus.current = row?.querySelector<HTMLElement>("[data-project-heading], [data-command-row]")
          ?? trigger?.closest("section")?.querySelector<HTMLElement>("button") ?? null;
      }}
      getReturnFocus={() => returnFocus.current}
      trigger={props => <Button {...props} type="button" variant="ghost" size="icon-sm"
        className="text-destructive hover:text-destructive" aria-label={message}>
        <CircleAlert className="size-4" aria-hidden="true" />
      </Button>}>
      <div className="flex items-start gap-1">
        <span className="min-w-0 flex-1 px-2 py-1.5 text-xs text-destructive [overflow-wrap:anywhere]">{message}</span>
        <ActionMenuItem className="size-7 min-h-7 shrink-0 justify-center p-0" aria-label={m.close}
          disabled={saving} aria-busy={saving} onSelect={event => {
            event.preventDefault();
            setSaving(true); setSaveFailed(false);
            void dismissFailureNotice(noticeRunId, noticeCommandId)
              .catch(() => setSaveFailed(true))
              .finally(() => setSaving(false));
          }}><X aria-hidden="true" /></ActionMenuItem>
      </div>
      {saveFailed && <p role="alert" className="px-2 py-1.5 text-xs text-destructive">{m.failureNoticeSaveFailed}</p>}
      {run && (run.status === "failed" || run.status === "unknown" || error === "alreadyRunning") && onOutput &&
        <ActionMenuItem onSelect={onOutput}><FileText aria-hidden="true" />{m.viewRun}</ActionMenuItem>}
      {onEdit && error !== "alreadyRunning" && run?.status !== "unknown" &&
        <ActionMenuItem onSelect={onEdit}><Pencil aria-hidden="true" />{m.editCommand}</ActionMenuItem>}
    </ActionMenu>
  );
}
