import type { Run } from "../model";

export type ListSort = "recent" | "original";
export type ListSortProps = { sort: ListSort; onSortChange: (sort: ListSort) => void };

export function latestRunTimes(runs: readonly Run[]) {
  const times = new Map<string, number>();
  for (const run of runs) {
    const time = Date.parse(run.time);
    if (Number.isFinite(time) && time > (times.get(run.commandId) ?? -Infinity)) {
      times.set(run.commandId, time);
    }
  }
  return times;
}

export function sortByRecentRun<T extends { id: string }>(items: T[], times: ReadonlyMap<string, number>, sort: ListSort): T[] {
  if (sort === "original") return items;
  return [...items].sort((a, b) => {
    const first = times.get(a.id), second = times.get(b.id);
    if (first === undefined) return second === undefined ? 0 : 1;
    if (second === undefined) return -1;
    return second - first;
  });
}
