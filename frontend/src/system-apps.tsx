import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { ChevronRight, LayoutGrid, LoaderCircle, Pin, PinOff, RefreshCw } from "lucide-react";
import { Button } from "@/renderer/components/ui/button";
import { ContextMenu, ContextMenuContent, ContextMenuItem, ContextMenuTrigger } from "@/renderer/components/ui/context-menu";
import {
  DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuTrigger,
} from "@/renderer/components/ui/dropdown-menu";
import { api } from "./api";
import type { Messages } from "./messages";
import { usePageVirtualizer } from "./page-virtualizer";
import { HighlightText, rankByScore, scoreMultiTerm } from "./search";
import { SearchBar } from "./search-bar";

type AppItem = { id: string; name: string; source?: string };
type Catalog = { items: AppItem[]; pins: string[] };
type AppProps = { apps: ReturnType<typeof useSystemApps>; m: Messages };
const pinLimit = 3;

function filterApps(items: AppItem[], query: string) {
  if (!query.trim()) return items;
  return rankByScore(items, query, app => scoreMultiTerm(query, [
    { value: app.name, weight: 4, subsequence: true },
    { value: app.source ?? "", weight: 1 },
  ]));
}

export function useSystemApps(query: string, platform: string, locale: string) {
  const enabled = platform === "windows" || platform === "darwin";
  const [catalog, setCatalog] = useState<Catalog>({ items: [], pins: [] });
  const [error, setError] = useState<keyof Messages>();
  const [opening, setOpening] = useState<string>();
  const [busy, setBusy] = useState<"loading" | "saving">();
  const pending = useRef<AbortController | null>(null);
  const refreshed = useRef(0);

  const refresh = useCallback(async () => {
    if (!enabled || pending.current) return;
    const request = new AbortController();
    pending.current = request;
    setBusy("loading");
    setError(undefined);
    try {
      const data = await api<Catalog>("system-apps", "GET", undefined, request.signal);
      if (request.signal.aborted) return;
      refreshed.current = Date.now();
      setCatalog(data);
    } catch {
      if (!request.signal.aborted) setError("systemAppsLoadFailed");
    } finally {
      if (pending.current === request) {
        pending.current = null;
        setBusy(undefined);
      }
    }
  }, [enabled]);
  useEffect(() => {
    void refresh();
    const onFocus = () => { if (Date.now() - refreshed.current > 60000) void refresh(); };
    window.addEventListener("focus", onFocus);
    return () => {
      window.removeEventListener("focus", onFocus);
      pending.current?.abort();
      pending.current = null;
    };
  }, [refresh]);

  const items = useMemo(() => {
    const order = new Intl.Collator(locale || undefined, { numeric: true, sensitivity: "base" });
    return [...catalog.items].sort((a, b) => order.compare(a.name, b.name));
  }, [catalog.items, locale]);
  const pins = useMemo(() => catalog.pins.flatMap(id => items.find(app => app.id === id) ?? []), [items, catalog.pins]);
  const matches = useMemo(() => filterApps(items, query), [items, query]);

  async function launch(app: AppItem) {
    if (opening) return;
    setOpening(app.id);
    setError(undefined);
    try {
      await api("system-apps", "POST", { id: app.id });
    } catch (cause) {
      setError(cause instanceof Error && cause.message === "systemAppUnavailable" ? "systemAppUnavailable" : "systemAppOpenFailed");
    } finally {
      setOpening(undefined);
    }
  }

  async function togglePin(app: AppItem, replace?: AppItem) {
    if (pending.current) return;
    const ids = pins.map(pin => pin.id);
    const next = replace ? ids.map(id => id === replace.id ? app.id : id)
      : ids.includes(app.id) ? ids.filter(id => id !== app.id) : [...ids, app.id];
    const request = new AbortController();
    pending.current = request;
    setBusy("saving");
    setError(undefined);
    try {
      const saved = await api<string[]>("system-apps", "PUT", { pins: next, previous: catalog.pins }, request.signal);
      setCatalog(old => ({ ...old, pins: saved }));
    } catch (cause) {
      setError(cause instanceof Error && cause.message === "conflict" ? "conflict" : "storageFailed");
    } finally {
      pending.current = null;
      setBusy(undefined);
    }
  }

  const platformLabel = platform === "darwin" ? "macOS" : "Windows";
  return { enabled, platformLabel, items, matches, pins, error, busy, opening, refresh, launch, togglePin };
}

// Only visible rows request icons. Bound memory for large macOS bundles.
const icons = new Map<string, string>();
function AppIcon({ app, opening }: { app: AppItem; opening?: string }) {
  const [icon, setIcon] = useState(() => icons.get(app.id));
  useEffect(() => {
    if (icons.has(app.id)) return;
    const request = new AbortController();
    const delay = setTimeout(() => {
      void api<string>("system-apps?icon=" + encodeURIComponent(app.id), "GET", undefined, request.signal)
        .then(value => {
          if (request.signal.aborted) return;
          if (icons.size >= 80) icons.delete(icons.keys().next().value!);
          icons.set(app.id, value);
          setIcon(value);
        }).catch(() => {});
    }, 50);
    return () => { clearTimeout(delay); request.abort(); };
  }, [app.id]);
  if (opening === app.id) return <LoaderCircle aria-hidden="true" className="size-5 motion-safe:animate-spin" />;
  if (icon) return <img className="size-6 shrink-0 object-contain" src={icon} alt="" draggable={false} onError={() => setIcon("")} />;
  return <span aria-hidden="true" className="grid size-6 shrink-0 place-items-center rounded-sm bg-hover-strong text-xs font-semibold">
    {Array.from(app.name)[0]}
  </span>;
}

function AppError({ apps, m }: AppProps) {
  if (!apps.error) return null;
  return <div role="alert" className="flex items-center justify-between gap-2 px-3 py-1 text-xs text-destructive">
    {m[apps.error]}
    <Button variant="ghost" size="sm" disabled={!!apps.busy} onClick={apps.refresh}>{m.reload}</Button>
  </div>;
}

function label(app: AppItem) {
  return app.source ? app.name + " · " + app.source : app.name;
}

function AppRow({ apps, m, app, query }: AppProps & { app: AppItem; query: string }) {
  const pinned = apps.pins.some(pin => pin.id === app.id);
  const replace = !pinned && apps.pins.length === pinLimit;
  const action = pinned ? m.unpinApp : replace ? m.replacePinnedApp : m.pinApp;
  const pin = <Button variant="ghost" size="icon-sm" title={action} aria-label={action + " · " + label(app)}
    aria-pressed={pinned} disabled={!!apps.busy} onClick={replace ? undefined : () => void apps.togglePin(app)}>
    <Pin aria-hidden="true" className={pinned ? "size-4 fill-current text-selected-foreground" : "size-4 text-muted-foreground"} />
  </Button>;

  return <div className="flex h-12 items-center gap-1 px-2 hover:bg-hover focus-within:bg-hover">
    <Button variant="ghost" className="h-10 min-w-0 flex-1 justify-start gap-3 px-1 text-left font-normal hover:bg-transparent"
      title={label(app)} data-system-app={app.id} aria-busy={apps.opening === app.id}
      aria-disabled={!!apps.opening} onClick={() => void apps.launch(app)}>
      <AppIcon app={app} opening={apps.opening}/>
      <span className="min-w-0 truncate"><HighlightText text={app.name} query={query} /></span>
      {app.source && <span className="ml-auto max-w-[44%] truncate text-xs text-muted-foreground">{app.source}</span>}
    </Button>
    {replace ? <DropdownMenu>
      <DropdownMenuTrigger asChild>{pin}</DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <DropdownMenuLabel>{m.replacePinnedApp}</DropdownMenuLabel>
        {apps.pins.map(old => <DropdownMenuItem key={old.id} onSelect={() => void apps.togglePin(app, old)}>
          <AppIcon app={old} /><span className="truncate">{label(old)}</span>
        </DropdownMenuItem>)}
      </DropdownMenuContent>
    </DropdownMenu> : pin}
  </div>;
}

export function AppShelf({ apps, m, query, onBrowse }: AppProps & { query: string; onBrowse: () => void }) {
  const searching = !!query.trim();
  const group = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (query.trim()) group.current?.scrollIntoView({ block: "nearest" });
  }, [query]);
  return <div ref={group} className={searching ? "border-b border-border pb-1" : "shrink-0 border-t border-border py-1.5"}
    role="group" aria-label={m.systemApps} onKeyDown={event => {
      const buttons = Array.from(event.currentTarget.querySelectorAll<HTMLElement>("[data-system-app]"));
      const current = buttons.indexOf(event.target as HTMLElement);
      if (current === -1) return;
      const keys = searching ? ["ArrowUp", "ArrowDown"] : ["ArrowLeft", "ArrowRight"];
      if (!keys.includes(event.key)) return;
      event.preventDefault();
      buttons[current + (event.key === keys[0] ? -1 : 1)]?.focus();
    }}>
    <div className="@container/apps flex items-center gap-1 px-2">
      <Button variant="ghost" className="min-w-0 flex-1 justify-start gap-1.5 px-1" onClick={onBrowse}
        aria-label={m.systemApps + " · " + apps.platformLabel}>
        <LayoutGrid className="size-4 text-muted-foreground" aria-hidden="true"/>
        <span className="truncate">{m.systemApps}</span>
        {searching ? <span className="text-xs font-normal text-muted-foreground tabular-nums">{apps.matches.length}</span> :
          <span className="hidden text-xs font-normal text-muted-foreground @min-[20rem]/apps:inline">{apps.platformLabel}</span>}
        <ChevronRight className="size-4 text-muted-foreground" aria-hidden="true"/>
      </Button>
      {!searching && apps.pins.map(app => <ContextMenu key={app.id}>
        <ContextMenuTrigger asChild>
          <Button size="icon" variant="ghost" data-system-app={app.id}
            aria-label={label(app)} title={label(app)} aria-busy={apps.opening === app.id} aria-disabled={!!apps.opening}
            onClick={() => void apps.launch(app)}><AppIcon app={app} opening={apps.opening} /></Button>
        </ContextMenuTrigger>
        <ContextMenuContent>
          <ContextMenuItem disabled={!!apps.busy} onSelect={() => void apps.togglePin(app)}>
            <PinOff aria-hidden="true" className="size-4"/>{m.unpinApp}
          </ContextMenuItem>
        </ContextMenuContent>
      </ContextMenu>)}
    </div>
    {searching && apps.matches.slice(0, 2).map(app => <AppRow key={app.id} app={app} apps={apps} m={m} query={query} />)}
    <AppError apps={apps} m={m}/>
  </div>;
}

export function AppBrowser({ apps, m, initialQuery }: AppProps & { initialQuery: string }) {
  const [query, setQuery] = useState(initialQuery);
  const matches = useMemo(() => filterApps(apps.items, query), [apps.items, query]);
  const container = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const virtualizer = usePageVirtualizer({
    count: matches.length, getScrollElement: () => container.current, getItemKey: i => matches[i].id,
    estimateSize: () => 48, overscan: 4, useFlushSync: false,
  });
  useEffect(() => { input.current?.focus(); input.current?.select(); }, []);
  function focusRow(index: number) {
    const app = matches[index];
    if (!app) return;
    virtualizer.scrollToIndex(index, { align: "auto" });
    requestAnimationFrame(() => {
      container.current?.querySelector<HTMLElement>(`[data-system-app="${app.id}"]`)?.focus({ preventScroll: true });
    });
  }

  return <>
    <div className="flex h-12 shrink-0 items-center justify-between gap-2 border-b border-border px-3">
      <span className="text-sm text-muted-foreground">{apps.platformLabel} · {matches.length}</span>
      <Button variant="ghost" size="icon-sm" title={m.refresh} aria-label={m.refresh} disabled={!!apps.busy} onClick={apps.refresh}>
        <RefreshCw aria-hidden="true" className={apps.busy === "loading" ? "size-4 motion-safe:animate-spin" : "size-4"} />
      </Button>
    </div>
    <AppError apps={apps} m={m} />
    <div ref={container} className="min-h-0 flex-1 overflow-auto overscroll-contain" onKeyDown={event => {
      const id = (event.target as HTMLElement).dataset.systemApp;
      if (!id || !["ArrowUp", "ArrowDown", "Home", "End"].includes(event.key)) return;
      const i = matches.findIndex(app => app.id === id);
      event.preventDefault();
      focusRow(event.key === "Home" ? 0 : event.key === "End" ? matches.length - 1 : i + (event.key === "ArrowDown" ? 1 : -1));
    }}>
      {matches.length > 0 ? <div role="list" aria-label={m.systemApps} style={{ position: "relative", height: virtualizer.getTotalSize() }}>
        {virtualizer.getVirtualItems().map(row => <div key={row.key}
          role="listitem" aria-posinset={row.index + 1} aria-setsize={matches.length}
          style={{ position: "absolute", top: 0, width: "100%", transform: `translateY(${row.start}px)` }}>
          <AppRow app={matches[row.index]} query={query} apps={apps} m={m} />
        </div>)}
      </div> : !apps.error && <p role="status" className="px-4 py-8 text-sm text-muted-foreground">
        {apps.busy === "loading" ? m.loading : query.trim() ? m.emptyResults : m.emptyApps}
      </p>}
    </div>
    <SearchBar m={m} label={m.searchApps} value={query} inputRef={input}
      onChange={value => { setQuery(value); virtualizer.scrollToOffset(0); }}
      onEnter={() => { if (matches.length) void apps.launch(matches[0]); }}
      onNavigate={edge => focusRow(edge === "first" ? 0 : matches.length - 1)} />
  </>;
}
