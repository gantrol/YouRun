import { api } from "../api";

const legacyStorageKey = "yourun.dismissed-run-failures";
const listeners = new Set<() => void>();
const dismissedLaunches = new Set<string>();
const dismissedRuns = new Set<string>();
const pending = new Map<string, Promise<void>>();
// Component previews stay in memory; the real app initializes persistence before mounting.
let persistent = false;
const notify = () => listeners.forEach(listener => listener());

export async function refreshFailureNotices() {
  const saved = await api<{ runIds: string[] }>("failure-notices");
  for (const id of saved.runIds) dismissedRuns.add(id);
  notify();
}

export async function initializeFailureNotices() {
  await refreshFailureNotices();
  let legacy: string[] = [];
  try {
    const stored: unknown = JSON.parse(localStorage.getItem(legacyStorageKey) ?? "[]");
    if (Array.isArray(stored)) legacy = stored.filter((id): id is string => typeof id === "string" && /^[A-Za-z0-9_-]{1,80}$/.test(id));
  } catch { /* The database is authoritative when the old browser cache is unavailable. */ }
  for (let offset = 0; offset < legacy.length; offset += 1000) {
    const runIds = legacy.slice(offset, offset + 1000);
    await api("failure-notices", "POST", { runIds });
    for (const id of runIds) dismissedRuns.add(id);
  }
  try { localStorage.removeItem(legacyStorageKey); } catch { /* Migration is idempotent. */ }
  persistent = true;
  notify();
}

export function subscribeFailureNotices(listener: () => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

export function isFailureDismissed(runId?: string, commandId?: string) {
  return runId ? dismissedRuns.has(runId) : !!commandId && dismissedLaunches.has(commandId);
}

export function dismissFailureNotice(runId?: string, commandId?: string): Promise<void> {
  if (!runId) {
    if (commandId) dismissedLaunches.add(commandId);
    notify();
    return Promise.resolve();
  }
  if (dismissedRuns.has(runId)) return Promise.resolve();
  const existing = pending.get(runId);
  if (existing) return existing;
  const task = (persistent ? api("failure-notices", "POST", { runIds: [runId] }) : Promise.resolve())
    .then(() => { dismissedRuns.add(runId); notify(); })
    .finally(() => { pending.delete(runId); });
  pending.set(runId, task);
  return task;
}

export async function flushFailureNotices() {
  await Promise.all(pending.values());
}

export function hasPendingFailureNotices() {
  return pending.size > 0;
}

export function resetLaunchFailureNotice(commandId: string) {
  if (dismissedLaunches.delete(commandId)) notify();
}

