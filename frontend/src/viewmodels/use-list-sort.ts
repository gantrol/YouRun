import { useState } from "react";
import type { ListSort } from "../models/list-sort";

const storageKey = "yourun.listSort";

export function useListSort() {
  const [sort, setSort] = useState<ListSort>(() => {
    try { return localStorage.getItem(storageKey) === "original" ? "original" : "recent"; }
    catch { return "recent"; }
  });
  function onSortChange(value: ListSort) {
    setSort(value);
    try { localStorage.setItem(storageKey, value); }
    catch { /* Sorting remains available for this session. */ }
  }
  return { sort, onSortChange };
}
