import { useCallback, useEffect, useRef, useState } from 'react'
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from '@/components/ui/empty'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { ConsoleHeader } from '@/features/console/layouts/ConsoleHeader'
import { MetricBar } from '@/features/console/components/performance/MetricBar'
import { MetricCard } from '@/features/console/layouts/MetricCard'
import {
  formatBytes,
  formatCount,
  formatPair,
  formatPercent,
  parseName,
  readingFor,
  registerReading,
  unavailable,
  type MetricBodyProps,
} from '@/features/console/config/performanceRegistry'
import { useWailsEvent } from '@/hooks/useWailsEvent'
import { useText } from '@/locales'
import { performanceService, type PerformanceGroup, type PerformanceMetric } from '@/services/performance'
import { settingService } from '@/services/setting'

// The readings the collectors produce, declared once for the whole panel.
//
// Registering at module scope rather than inside the component: the table describes the backend's vocabulary, which does
// not depend on a render. A group that needed a different rendering of the same name would register it while composing
// its own view, and that entry would replace this one.
registerReading('cpu_times', {
  // A counter: the seconds the process has used since it started, split so a reader can see where they went.
  format: (value) =>
    formatPair(
      value,
      { key: 'user', label: 'u' },
      { key: 'system', label: 's' },
      (seconds) => `${seconds.toFixed(1)}s`,
    ),
})
registerReading('cpu_percent', {
  format: formatPercent,
  // A percentage is the one reading with a natural full scale, so it is the one that gets a bar.
  body: ({ value }: MetricBodyProps) => <MetricBar percent={typeof value === 'number' ? value : 0} />,
})
registerReading('cpu_times_percent', {
  format: (value) =>
    formatPair(
      value,
      { key: 'user', label: 'u' },
      { key: 'system', label: 's' },
      (share) => `${share.toFixed(0)}%`,
    ),
})
registerReading('memory_percent', {
  format: formatPercent,
  body: ({ value }: MetricBodyProps) => <MetricBar percent={typeof value === 'number' ? value : 0} />,
})
registerReading('cpu_cores', { format: (value) => (typeof value === 'number' ? formatCount(value) : unavailable) })
registerReading('cpu_threads', { format: (value) => (typeof value === 'number' ? formatCount(value) : unavailable) })
registerReading('memory_rss', { format: (value) => (typeof value === 'number' ? formatBytes(value) : unavailable) })
registerReading('memory_swap', { format: (value) => (typeof value === 'number' ? formatBytes(value) : unavailable) })
registerReading('disk_io_counters', {
  format: (value) =>
    formatPair(value, { key: 'read', label: 'R' }, { key: 'written', label: 'W' }, formatBytes),
})
registerReading('net_io_counters', {
  format: (value) =>
    formatPair(value, { key: 'received', label: '↓' }, { key: 'sent', label: '↑' }, formatBytes),
})
registerReading('net_connections', { format: (value) => (typeof value === 'number' ? formatCount(value) : unavailable) })
registerReading('net_protocols', {
  format: (value) =>
    formatPair(value, { key: 'tcp', label: 'TCP' }, { key: 'udp', label: 'UDP' }, formatCount),
})

// fallbackRefresh is the pace used until the document is read, matching the service's own default.
const fallbackRefresh = 1000

// readInterval turns "<number> <unit>" into milliseconds, keeping the fallback when the text does not parse.
function readInterval(value: unknown): number {
  if (typeof value !== 'string') {
    return fallbackRefresh
  }
  const match = /^\s*([0-9]+(?:\.[0-9]+)?)\s*(ms|s|m|h)?\s*$/.exec(value)
  if (!match) {
    return fallbackRefresh
  }
  const amount = Number(match[1])
  const unit = match[2] ?? 's'
  const scale = unit === 'h' ? 3600000 : unit === 'm' ? 60000 : unit === 'ms' ? 1 : 1000
  const milliseconds = Math.round(amount * scale)
  return milliseconds > 0 ? milliseconds : fallbackRefresh
}

// numeric turns a metric value into a number. The engine sends numbers for everything it measures today; a value that is
// not one renders as a dash rather than as NaN, which would be worse than admitting it is unreadable.
function numeric(value: unknown): number | null {
  if (typeof value === 'number' && Number.isFinite(value)) {
    return value
  }
  return null
}

// ConsolePerformanceView is the performance panel of the console.
//
// The header keeps the arrangement the log view uses. The body polls one group at the pace the engine samples it: asking
// faster would return the same reading twice, and asking slower would leave the panel behind what the loop already
// measured.
export function ConsolePerformanceView() {
  const text = useText()
  const [groups, setGroups] = useState<PerformanceGroup[]>([])
  const [group, setGroup] = useState<PerformanceGroup | null>(null)
  const [metrics, setMetrics] = useState<PerformanceMetric[]>([])
  // refresh is the panel's own pace, read from the settings document. It is not the collectors' sampling period: they
  // run on their own schedule, and the panel only decides how often it takes their view.
  const [refresh, setRefresh] = useState(fallbackRefresh)
  // sampled records whether a sample has ever arrived. Without it an empty answer is indistinguishable from one that has
  // not come back yet, and the panel would show a skeleton where it should say the group has nothing to show.
  const [sampled, setSampled] = useState(false)
  const [error, setError] = useState<string | null>(null)

  // The available groups come from the engine, so a group the document left out never appears in the switcher.
  useEffect(() => {
    let cancelled = false
    performanceService
      .groups()
      .then((available) => {
        if (cancelled || available.length === 0) {
          return
        }
        setGroups(available)
        setGroup((current) => current ?? available[0])
      })
      .catch((cause: unknown) => {
        if (!cancelled) {
          setError(cause instanceof Error ? cause.message : 'performance groups unavailable')
        }
      })
    return () => {
      cancelled = true
    }
  }, [])

  const read = useCallback((target: PerformanceGroup) => {
    performanceService
      .snapshot(target)
      .then((snapshot) => {
        setMetrics(snapshot.items)
        setSampled(true)
        setError(null)
      })
      .catch((cause: unknown) => {
        setError(cause instanceof Error ? cause.message : 'performance sample unavailable')
      })
  }, [])

  // The pace comes from the document, and the same read runs when a save lands so the dialog and the panel agree.
  const reloadPace = useCallback(() => {
    settingService
      .load()
      .then((document) => {
        const performance = (document.values.general as Record<string, unknown> | undefined)?.performance as
          | Record<string, unknown>
          | undefined
        setRefresh(readInterval(performance?.refreshInterval))
      })
      .catch(() => undefined)
  }, [])

  useEffect(() => {
    reloadPace()
  }, [reloadPace])

  useWailsEvent('setting::changed', reloadPace)

  // The newest group, read by the timer without making the timer depend on it. Switching groups must not rebuild the
  // loop: a rebuild restarts the interval, so a few quick switches would keep pushing the next read further away.
  const currentGroup = useRef<PerformanceGroup | null>(null)
  currentGroup.current = group

  useEffect(() => {
    const timer = window.setInterval(() => {
      if (currentGroup.current) {
        read(currentGroup.current)
      }
    }, refresh)
    return () => window.clearInterval(timer)
  }, [refresh, read])

  // A switch reads once at once, so the new group fills without waiting for the next tick.
  useEffect(() => {
    if (group) {
      read(group)
    }
  }, [group, read])

  const current = group ? text.console.performance.metrics[group] : ''

  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col">
      <ConsoleHeader
        leading={
          // A third of this half, not of the whole bar: the header already halves the width, and the control takes a
          // third of what it was given. The balance stays empty until the sampling feature needs it.
          <div className="w-1/3 min-w-0">
            <Select
              value={group ?? ''}
              onValueChange={(next) => setGroup(String(next) as PerformanceGroup)}
              items={groups.map((entry) => ({ value: entry, label: text.console.performance.metrics[entry] }))}
            >
              <SelectTrigger className="h-8 w-full text-xs" aria-label={text.console.performance.metricLabel}>
                <SelectValue placeholder={current} />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false}>
                {groups.map((entry) => (
                  <SelectItem key={entry} value={entry}>
                    {text.console.performance.metrics[entry]}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        }
      />

      {error ? (
        <p className="p-4 text-xs text-destructive">{error}</p>
      ) : !group || !sampled ? (
        // The switcher has no options yet, or the first answer has not arrived: a stack of placeholders holds the layout
        // that the readings will fill, so the panel does not jump when they do.
        <div className="flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto p-2">
          {[0, 1, 2].map((index) => (
            <Skeleton key={index} className="h-12 w-full rounded-lg" />
          ))}
        </div>
      ) : metrics.length === 0 ? (
        // Sampled, and the group has nothing: the collector produced no reading this tick.
        <Empty className="min-h-0 flex-1">
          <EmptyHeader>
            <EmptyTitle className="text-sm">{text.console.performance.empty.title}</EmptyTitle>
            <EmptyDescription className="text-xs">{text.console.performance.empty.description}</EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        // One reading per row, scrolling in y. Full width per item so a name and its value stay on the same line, and a
        // body that needs the row has the whole of it.
        <div className="flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto p-2">
          {metrics.map((metric) => {
            const { reading, volume } = parseName(metric.name)
            const declared = readingFor(reading)
            // The text comes from format, which reads whatever shape the reading carries: a number for a plain
            // measurement, an object for a split one. Only the body needs a number, because a bar is a number on a scale.
            const measure = numeric(metric.value)
            const Body = measure === null ? undefined : declared?.body

            return (
              <MetricCard
                key={metric.id}
                name={readingLabel(text, reading)}
                volume={volume}
                value={declared?.format(metric.value) ?? unavailable}
                // An unreadable value gets no body: a bar needs a number, and a body that guessed one would draw a shape
                // for a reading that did not arrive.
                body={Body && measure !== null ? <Body value={measure} /> : undefined}
              />
            )
          })}
        </div>
      )}
    </div>
  )
}

// readingLabel resolves a reading name to its localized caption, falling back to the name itself so a collector added
// later shows up named rather than blank.
function readingLabel(text: ReturnType<typeof useText>, reading: string): string {
  const table = text.console.performance.readings as Record<string, string | undefined>
  return table[reading] ?? reading
}
