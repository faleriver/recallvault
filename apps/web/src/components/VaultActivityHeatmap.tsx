"use client";

import { useMemo, useState } from "react";
import type { ItemSummary } from "@/lib/api-client";

interface VaultActivityHeatmapProps {
  items: ItemSummary[];
}

interface DayCell {
  key: string;
  label: string;
  count: number;
  level: 0 | 1 | 2 | 3 | 4;
}

const WEEKS = 12;
const DAYS_PER_WEEK = 7;

function toLocalDateKey(d: Date): string {
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, "0");
  const day = String(d.getDate()).padStart(2, "0");
  return `${y}-${m}-${day}`;
}

/**
 * Memos-inspired 12-week personal memory activity heatmap.
 * Computed client-side from loaded fragment timestamps (zero extra network calls).
 */
export function VaultActivityHeatmap({ items }: VaultActivityHeatmapProps) {
  const [hovered, setHovered] = useState<DayCell | null>(null);

  const { columns, activeDays, totalInWindow } = useMemo(() => {
    const counts = new Map<string, number>();
    for (const item of items) {
      const parsed = new Date(item.created_at);
      if (Number.isNaN(parsed.getTime())) continue;
      const k = toLocalDateKey(parsed);
      counts.set(k, (counts.get(k) ?? 0) + 1);
    }

    // Align the final column so today sits in the last week
    const today = new Date();
    today.setHours(0, 0, 0, 0);
    const totalDays = WEEKS * DAYS_PER_WEEK;
    const startDate = new Date(today);
    startDate.setDate(today.getDate() - (totalDays - 1));

    let maxCount = 0;
    let active = 0;
    let total = 0;
    const flat: DayCell[] = [];

    for (let i = 0; i < totalDays; i++) {
      const cur = new Date(startDate);
      cur.setDate(startDate.getDate() + i);
      const key = toLocalDateKey(cur);
      const count = counts.get(key) ?? 0;
      if (count > maxCount) maxCount = count;
      if (count > 0) active++;
      total += count;
      flat.push({
        key,
        label: cur.toLocaleDateString(undefined, { month: "short", day: "numeric" }),
        count,
        level: 0,
      });
    }

    const cols: DayCell[][] = [];
    for (let w = 0; w < WEEKS; w++) {
      const col: DayCell[] = [];
      for (let d = 0; d < DAYS_PER_WEEK; d++) {
        const cell = flat[w * DAYS_PER_WEEK + d];
        let level: 0 | 1 | 2 | 3 | 4 = 0;
        if (cell.count > 0) {
          if (maxCount <= 1) level = 3;
          else {
            const ratio = cell.count / maxCount;
            if (ratio >= 0.75) level = 4;
            else if (ratio >= 0.45) level = 3;
            else if (ratio >= 0.2) level = 2;
            else level = 1;
          }
        }
        col.push({ ...cell, level });
      }
      cols.push(col);
    }

    return { columns: cols, activeDays: active, totalInWindow: total };
  }, [items]);

  const levelClass = (level: DayCell["level"]) => {
    switch (level) {
      case 1:
        return "bg-sky-400/25 dark:bg-sky-500/25";
      case 2:
        return "bg-sky-500/45 dark:bg-sky-400/45";
      case 3:
        return "bg-sky-500/75 dark:bg-sky-400/75";
      case 4:
        return "bg-sky-600 dark:bg-sky-300";
      default:
        return "bg-stone-200/80 dark:bg-white/[0.055]";
    }
  };

  return (
    <div className="rounded-xl border border-stone-200/80 bg-white/65 px-3 py-2.5 dark:border-white/[0.06] dark:bg-white/[0.02]">
      <div className="mb-2 flex items-center justify-between gap-2 text-[10px]">
        <span className="font-semibold uppercase tracking-[0.07em] text-stone-400 dark:text-zinc-500">
          Activity
        </span>
        <span className="truncate font-mono text-[10px] text-stone-500 dark:text-zinc-400">
          {hovered
            ? `${hovered.label} · ${hovered.count} ${hovered.count === 1 ? "item" : "items"}`
            : `${totalInWindow} in 12w · ${activeDays}d`}
        </span>
      </div>

      <div
        className="grid grid-cols-12 gap-[3px]"
        onMouseLeave={() => setHovered(null)}
        role="img"
        aria-label={`Vault capture activity over the last 12 weeks: ${totalInWindow} fragments across ${activeDays} active days`}
      >
        {columns.map((col, wIdx) => (
          <div key={wIdx} className="grid grid-rows-7 gap-[3px]">
            {col.map((cell) => (
              <button
                key={cell.key}
                type="button"
                tabIndex={-1}
                onMouseEnter={() => setHovered(cell)}
                className={`h-[10px] w-full rounded-[2.5px] transition-transform duration-150 hover:scale-125 ${levelClass(
                  cell.level,
                )}`}
                aria-label={`${cell.label}: ${cell.count} fragments`}
              />
            ))}
          </div>
        ))}
      </div>
    </div>
  );
}
