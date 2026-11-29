// MetricBar draws one number against its full scale.
//
// A bar rather than a chart: a percentage already has a denominator, so the only question left is how full it is. A chart
// would need axes and a history to say anything a bar does not say at a glance.
export function MetricBar({ percent }: { percent: number }) {
  // Clamped rather than trusted: a collector reporting 100.4 would otherwise draw past the track and the overflow would
  // be hidden, which looks like a rendering fault instead of a rounding one.
  const width = Math.max(0, Math.min(100, percent))

  return (
    <div className="h-1 w-full overflow-hidden rounded-full bg-muted" role="presentation">
      <div className="h-full rounded-full bg-primary transition-[width] duration-500" style={{ width: `${width}%` }} />
    </div>
  )
}
