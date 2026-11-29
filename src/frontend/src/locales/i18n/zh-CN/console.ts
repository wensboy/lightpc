// Console holds the text of the console sheet: its navigation labels, the log panel and the empty state.
export const consoleText = {
  title: '控制台',
  description: '在一处查看应用的运行状态.',
  sections: {
    log: '日志',
    performance: '性能',
  },
  log: {
    listener: '日志监听器',
    filter: {
      level: '级别',
      pattern: '筛选（如 text, excludeText…）',
      patternLabel: '筛选日志',
    },
    levels: {
      debug: 'DEBUG',
      info: 'INFO',
      warn: 'WARN',
      error: 'ERROR',
    },

    actions: {
      clear: '清空日志',
      autoScroll: '自动滚动',
    },
    // 每个面板拥有自己的空状态: 日志说明自己的过滤器, 尚未实现的面板用占位文案. 共用一份会让除第一个面板外的
    // 文案都不成立.
    empty: {
      title: '暂无日志',
      description: '后端写入的记录会显示在这里. 如果预期有输出, 请切换来源或清除过滤器.',
    },
  },
  performance: {
    metricLabel: '指标',
    metrics: {
      cpu: 'CPU',
      mem: '内存',
      disk: '磁盘',
      net: '网络',
      pperf: '进程性能',
    },
    // 每条采集项一个标签. name 是引擎发送的键, 这张表把它翻成读者认得的说法.
    readings: {
      cpu_times: '处理器时间',
      cpu_percent: 'CPU 占用',
      cpu_times_percent: '时间构成',
      cpu_cores: '核心数',
      cpu_threads: '线程数',
      memory_percent: '内存占用',
      memory_rss: '常驻内存',
      memory_swap: '换出内存',
      disk_io_counters: '磁盘 I/O',
      net_io_counters: '网络 I/O',
      net_connections: '连接数',
      net_protocols: '协议套接字',
    },
    started: '采样起点',
    // 采样功能尚未落地, 面板用自己的措辞说明, 而不是复用日志文案.
    empty: {
      title: '暂无内容',
      description: '采样随对应功能一起落地. 上方的指标切换已经接好.',
    },
  },
  pending: {
    title: '暂无内容',
    description: '此面板随对应功能一起落地.',
  },
}
