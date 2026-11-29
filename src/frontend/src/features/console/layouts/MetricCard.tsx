import type { ReactNode } from 'react'

type MetricCardProps = {
  /** name is what the reading measures, already localized. */
  name: string
  /** volume distinguishes two readings of the same name, such as the mount points a disk group covers. */
  volume?: string
  /** value is the reading, already formatted with its unit. */
  value: string
  /**
   * body carries an optional second row for a reading that needs more than a number: a bar for a percentage, a table for
   * a breakdown. It is absent for every reading that is just a figure, which is most of them.
   */
  body?: ReactNode
}

// MetricCard is one reading in a performance group.
//
// Full width per row rather than a grid: a reading's name and its value sit at opposite ends of the same line, and a grid
// would put the value of one reading next to the name of another. Stacking them keeps each pair unambiguous, and it gives
// a body the whole width to draw in.
export function MetricCard({ name, volume, value, body }: MetricCardProps) {
  return (
    <div className="flex w-full flex-col gap-2 rounded-lg border bg-card px-3 py-2.5">
      {/* The same horizontal padding on both sides, so the name and the value sit the same distance from the edges. */}
      <div className="flex items-baseline justify-between gap-3">
        <p className="min-w-0 truncate text-xs text-muted-foreground" title={volume ? `${name} · ${volume}` : name}>
          {name}
          {volume ? <span className="text-muted-foreground/60"> · {volume}</span> : null}
        </p>
        <p className="shrink-0 text-sm font-medium tabular-nums">{value}</p>
      </div>
      {body}
    </div>
  )
}
