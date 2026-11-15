import { ArrowDownWideNarrow } from "lucide-react";
import { Button } from "@/renderer/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuTrigger } from "@/renderer/components/ui/dropdown-menu";
import type { ListSortProps } from "./models/list-sort";
import type { Messages } from "./messages";

export function ListSortMenu({ sort, onSortChange, m }: ListSortProps & { m: Messages }) {
  const label = `${m.sort}: ${sort === "recent" ? m.sortRecentRun : m.sortOriginal}`;
  return <DropdownMenu>
    <DropdownMenuTrigger asChild><Button variant="ghost" size="icon-sm" title={label} aria-label={label}>
      <ArrowDownWideNarrow className="size-4" aria-hidden="true" />
    </Button></DropdownMenuTrigger>
    <DropdownMenuContent align="end">
      <DropdownMenuRadioGroup value={sort} onValueChange={value => { if (value === "recent" || value === "original") onSortChange(value); }}>
        <DropdownMenuRadioItem value="recent">{m.sortRecentRun}</DropdownMenuRadioItem>
        <DropdownMenuRadioItem value="original">{m.sortOriginal}</DropdownMenuRadioItem>
      </DropdownMenuRadioGroup>
    </DropdownMenuContent>
  </DropdownMenu>;
}
