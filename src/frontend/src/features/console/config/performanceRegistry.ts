import type { ComponentType } from 'react'

/** MetricBodyProps is what a body component receives. */
export type MetricBodyProps = {
  /** value is the reading as the engine sent it: a number for a plain measurement, an object for a split one. */
  value: unknown
}

// Reading is how one metric is understood: what to call it, how to turn its number into text, and which component, if
// any, draws something beside that text.
//
// A registry rather than a switch in the view. A switch has to be edited by whoever adds a collector, and that edit lives
// in a component whose job is layout; a registry lets a group declare its readings where the group is composed, and it
// keeps the same name from being described twice.
export type Reading = {
  /** format turns the measured value into text with its unit. It receives the value as the engine sent it. */
  format: (value: unknown) => string
  /**
   * body draws something beside the number: a bar, a table, a sparkline. It is absent for every reading that is just a
   * figure, which is most of them, and that is why the row does not reserve space for one.
   */
  body?: ComponentType<MetricBodyProps>
}

const readings = new Map<string, Reading>()

/**
 * registerReading declares how a name is understood.
 *
 * Registering the same name twice replaces the earlier entry: a group that composes a reading differently should win over
 * a default registered at start up, and a hot reload during development should not leave two opinions behind.
 */
export function registerReading(name: string, reading: Reading): void {
  readings.set(name, reading)
}

/** readingFor answers how a name is understood, or undefined when nothing declared it. */
export function readingFor(name: string): Reading | undefined {
  return readings.get(name)
}

/** ParsedName splits a metric name into the reading and the volume it belongs to. */
export type ParsedName = {
  /** reading is the part before '@': "used" for "used@/home". */
  reading: string
  /** volume is the part after '@', empty when the name carries none. */
  volume: string
}

/**
 * parseName splits a metric name at '@'.
 *
 * The engine names a disk reading "used@/home" because one group covers several volumes. Everything else is a bare name,
 * and a bare name has no volume, so the caller always gets both parts and never has to test.
 */
export function parseName(name: string): ParsedName {
  const at = name.indexOf('@')
  if (at === -1) {
    return { reading: name, volume: '' }
  }
  return { reading: name.slice(0, at), volume: name.slice(at + 1) }
}

// byteUnits is the ladder a byte count climbs, smallest first.
const byteUnits = ['B', 'KiB', 'MiB', 'GiB', 'TiB'] as const

/** formatBytes renders a byte count with the unit that keeps it readable. */
export function formatBytes(bytes: number): string {
  let amount = bytes
  let unit = 0
  while (amount >= 1024 && unit < byteUnits.length - 1) {
    amount /= 1024
    unit++
  }
  // One decimal below ten, none above: "1.5 GiB" is informative, "1.534 GiB" is noise at a one second cadence.
  return `${amount < 10 && unit > 0 ? amount.toFixed(1) : Math.round(amount)} ${byteUnits[unit]}`
}

/** field reads one numeric field of an object value, or zero when it is absent. */
export function field(value: unknown, name: string): number {
  if (typeof value !== 'object' || value === null) {
    return 0
  }
  const entry = (value as Record<string, unknown>)[name]
  return typeof entry === 'number' && Number.isFinite(entry) ? entry : 0
}

/** formatSeconds renders a duration a collector reports in seconds. */
export function formatSeconds(seconds: number): string {
  if (seconds < 60) {
    return `${seconds.toFixed(1)} s`
  }
  const minutes = Math.floor(seconds / 60)
  return `${minutes} m ${Math.round(seconds % 60)} s`
}

/** formatCount renders a whole number. */
export function formatCount(value: number): string {
  return String(Math.round(value))
}

/** unavailable is what a reading draws when it carries no usable value. */
export const unavailable = 'N/A'

/** formatPercent renders a percentage to one decimal. */
export function formatPercent(value: unknown): string {
  return typeof value === 'number' ? `${value.toFixed(1)}%` : unavailable
}

/** formatSecondsValue renders a duration shaped as an object with a total. */
export function formatSecondsValue(value: unknown): string {
  return formatSeconds(field(value, 'total'))
}

/** formatPair renders two named fields of an object value, such as the read and written halves of a transfer. */
export function formatPair(
  value: unknown,
  first: { key: string; label: string },
  second: { key: string; label: string },
  render: (value: number) => string,
): string {
  return `${first.label} ${render(field(value, first.key))} · ${second.label} ${render(field(value, second.key))}`
}
