// Console holds the text of the console sheet: its navigation labels, the log panel and the empty state.
export const consoleText = {
  title: 'Console',
  description: 'Inspect the running application from one place.',
  sections: {
    log: 'Log',
    performance: 'Performance',
  },
  log: {
    listener: 'Log client',
    filter: {
      level: 'Level',
      pattern: 'Filter (e.g. text, excludeText…)',
      patternLabel: 'Filter logs',
    },
    levels: {
      debug: 'DEBUG',
      info: 'INFO',
      warn: 'WARN',
      error: 'ERROR',
    },
    actions: {
      clear: 'Clear logs',
      autoScroll: 'Auto scroll',
    },
    // Each panel owns its empty state: the log view explains its own filters, and a panel that has no implementation
    // yet gets the pending text instead of borrowing one. Sharing a single empty block made the copy wrong for every
    // panel but the first.
    empty: {
      title: 'No log records',
      description:
        'Records appear here as the backend writes them. Switch the source or clear the filters if you expected output.',
    },
  },
  performance: {
    metricLabel: 'Metric',
    metrics: {
      cpu: 'CPU',
      mem: 'Memory',
      disk: 'Disk',
      net: 'Network',
      pperf: 'Process perf',
    },
    // One label per reading the collectors produce. The name is the key the engine sends, so this table is what turns
    // "used@/" into something a reader recognises.
    readings: {
      cpu_times: 'Processor time',
      cpu_percent: 'CPU usage',
      cpu_times_percent: 'Time split',
      cpu_cores: 'Cores',
      cpu_threads: 'Threads',
      memory_percent: 'Memory usage',
      memory_rss: 'Resident memory',
      memory_swap: 'Swapped out',
      disk_io_counters: 'Disk I/O',
      net_io_counters: 'Network I/O',
      net_connections: 'Open connections',
      net_protocols: 'Protocol sockets',
    },
    started: 'Sampling since',
    // The sampling feature has not landed, so the panel speaks for itself instead of reusing the log copy.
    empty: {
      title: 'Nothing here yet',
      description: 'Sampling arrives with its own feature. The metric switcher above is already wired.',
    },
  },
  pending: {
    title: 'Nothing here yet',
    description: 'This panel lands with its own feature.',
  },
}
