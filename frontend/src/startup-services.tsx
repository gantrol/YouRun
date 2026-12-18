import { useMemo, useState } from "react";
import { Server } from "lucide-react";
import { Button } from "@/renderer/components/ui/button";
import { Checkbox } from "@/renderer/components/ui/checkbox";
import { Dialog, DialogContent, DialogTitle } from "@/renderer/components/ui/dialog";
import { Input } from "@/renderer/components/ui/input";
import { ExpandableList } from "./expandable-list";
import type { Messages } from "./messages";
import { commandTitle, type Command, type Project } from "./model";
import { commandSearchScore, HighlightText, rankByScore } from "./search";

export type StartupServices = { revision: number; commandIds: string[]; failures?: Record<string, string> };

export function StartupServicesDialog({ plan, commands, projects, m, busy, error, onClose, onSave }: {
  plan: StartupServices; commands: Command[]; projects: Project[]; m: Messages;
  busy: boolean; error: string; onClose: () => void; onSave: (ids: string[]) => void;
}) {
  const [query, setQuery] = useState("");
  const [selected, setSelected] = useState(() => new Set(plan.commandIds));
  const options = useMemo(() => {
    const names = new Map(projects.map(project => [project.id, project.name]));
    return commands.map(command => {
      const project = names.get(command.project ?? "");
      const reason = command.unavailable ? m.platformMismatch : command.fields.length ? m.startupRequiresInput :
        !command.directory.trim() ? m.unbound : "";
      const priority = plan.commandIds.includes(command.id) ? 0 : reason ? 3 : command.persistent ? 1 : 2;
      return { command, project, reason, priority };
    }).sort((a, b) => a.priority - b.priority);
  }, [commands, projects, m, plan]);
  const visible = useMemo(() => rankByScore(options, query, item =>
    commandSearchScore(item.command, query, m, item.project)), [options, query, m]);
  const ids = options.filter(item => !item.reason && selected.has(item.command.id)).map(item => item.command.id);
  const changed = ids.length !== plan.commandIds.length || ids.some(id => !plan.commandIds.includes(id));
  return <Dialog open onOpenChange={open => { if (!open && !busy) onClose(); }}>
    <DialogContent aria-describedby={undefined} className="flex max-h-[min(38rem,calc(100dvh-2rem))] flex-col gap-3"
      onEscapeKeyDown={event => {
        if (busy || query) event.preventDefault();
        if (!busy && query) setQuery("");
      }}
      onKeyDown={event => {
        if (event.key === "Escape") event.stopPropagation();
        if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "k") {
          event.preventDefault();
          event.currentTarget.querySelector("input")?.select();
        }
      }}>
      <DialogTitle className="flex items-center gap-2 font-semibold">
        <Server aria-hidden="true" className="size-4" />{m.startupServices}
      </DialogTitle>
      <Input type="search" autoFocus className="shrink-0" value={query} disabled={busy}
        aria-label={m.searchRuns} placeholder={m.searchRuns} onChange={event => setQuery(event.target.value)} />
      <div key={query} className="-mx-2 min-h-0 flex-1 overflow-auto overscroll-contain px-0.5">
        {!visible.length && <p role="status" className="px-2 py-5 text-sm text-muted-foreground">
          {query.trim() ? m.emptyResults : m.noCommands}
        </p>}
        <ExpandableList items={visible} m={m} limit={32} renderItem={({ command, project, reason }) => {
          const name = commandTitle(command, m);
          const title = [project, name].filter(Boolean).join(" · ");
          const checked = !reason && selected.has(command.id);
          const failure = plan.failures?.[command.id];
          return <li key={command.id}>
            <label title={[title, command.text, command.directory].join("\n")}
              className={`flex min-h-14 min-w-0 items-center gap-3 rounded-sm px-2 py-2 ${reason ? "text-muted-foreground" : "cursor-pointer hover:bg-hover"}`}>
              <Checkbox checked={checked} disabled={busy || !!reason || (!checked && ids.length >= 16)}
                onCheckedChange={value => setSelected(previous => {
                  const next = new Set(previous);
                  if (value === true) next.add(command.id); else next.delete(command.id);
                  return next;
                })} />
              <span className="min-w-0 flex-1">
                <span className="block truncate text-sm font-medium"><HighlightText text={title} query={query} /></span>
                <span className="flex min-w-0 gap-2 text-xs text-muted-foreground">
                  {reason || <>
                    {command.text !== name && <span className="max-w-[55%] truncate font-mono">
                      <HighlightText text={command.text} query={query} />
                    </span>}
                    <span className="min-w-0 flex-1 truncate"><HighlightText text={command.directory} query={query} /></span>
                  </>}
                </span>
                {failure && !reason && <span className="block text-xs text-destructive">
                  {m.startupFailures} · {m[failure as keyof Messages] || m.startFailed}
                </span>}
              </span>
            </label>
          </li>;
        }} />
      </div>
      {error && <p role="alert" className="text-xs text-destructive">{m[error as keyof Messages] || m.startupSaveFailed}</p>}
      <div className="flex shrink-0 items-center gap-2 border-t border-border pt-3">
        <span aria-live="polite" className="mr-auto text-xs text-muted-foreground tabular-nums">{m.selectedCommands} {ids.length}/16</span>
        <Button size="sm" variant="ghost" disabled={busy} onClick={onClose}>{m.cancel}</Button>
        <Button size="sm" disabled={!changed || busy || error === "conflict"} onClick={() => onSave(ids)}>{m.save}</Button>
      </div>
    </DialogContent>
  </Dialog>;
}
