# 08 - performance

> 核心目的: 指标采集与性能面板.
>
> ai agent 只能同步追加到末尾的 `## 细节` 段下.

## 对象与接口

| 类型 | 位置 | 说明 |
|---|---|---|
| `Metric[T]` | `domain/engine/performance` | 一条指标: `ID` / `Timestamp` / `Group` / `Name` / `Value`; 值泛型, 因为不同组上报的形状不同 |
| `Sample` | `domain/engine/performance` | `Metric[any]`, 引擎与收集器之间传递的统一形态 |
| `Collector` | `domain/engine/performance` | 生产者: `Group` / `Start` / `Collect` / `History` / `Stop` / `Restart` |
| `Client` | `domain/engine/performance` | 引擎对外能力: `Groups` / `Register` / `Collector(group)` |
| `Performance` | `engine/performance` | 注册表 + 生命周期, 不采集不存储 |
| `WindowCollector[T]` | `internal/perf` | 环形窗口: 按周期采样, 保留最近 N 条, 无 group 语义 |
| `WindowOptions` | `internal/perf` | `Interval` + `Capacity`, 由文档决定 |
| `CPU` / `Memory` / `Disk` / `Network` | `internal/perf` | 四个收集器, 各持一个窗口 |
| `PerformanceService` | `service/performance` | 后处理: 组列表、单次读数、历史窗口 |

引擎与收集器的分工: 引擎回答"有哪些生产者", 收集器回答"现在是多少". 引擎不持有循环, 也不保存读数——每个收集器自带窗口与调度, 引擎再存一份就只能是过时的第二份。

```go
cpu := perf.NewCPU().
	WithKeep(keep).
	WithWindow(perf.WindowOptions{Interval: time.Second, Capacity: 1024})
```

四个收集器的构造都是 `NewXxx()` 无参, 形状经链式选项传入; 不调 `WithWindow` 时用包内默认(1 秒 / 60 条)。

## 逻辑

```
文档 metrics[]
  └─ SetupPerformance: 每个条目 → 一个收集器
        ├─ WithKeep(names)       // 空数组表示全部保留
        └─ WithWindow(collectors.collector)
              └─ WindowCollector: ticker → yield → ring

engine.Start()
  └─ 逐个 collector.Start()
        └─ window.Start()   // 立刻采一拍, 不等第一个 tick

前端定时器 → PerformanceService.Snapshot(group)
  └─ engine.Collector(group) → collector.Collect()
        └─ window.Latest() → readings() → restrict()
```

- `WindowCollector.Start` 立即采一拍, 采样循环随后按 `interval` 运行; `Pause` 保留窗口, `Stop` 清空。
- `WithInterval` 在运行中通过 `adjust` 通道把新值交给循环, 由循环内 `ticker.Reset` 生效——ticker 不能在持有它的 goroutine 之外重置。
- 引擎 `Start` 先启动收集器再报告就绪, `Stop` 先切状态再停收集器; `Restart` 走 `Stop` → 各自 `Restart` → `Start`。
- 服务不缓存: `Snapshot` 与 `History` 每次直接问收集器, 缓存只会在两次读数之间制造第二份事实。

## 注意点

- 引擎不采集、不存储、不控制细节; 它只做注册、生命周期与按组取用。
- 过滤而非跳过生产: 每个收集器完整测完, 再由 `restrict` 按文档名单裁剪。名单外的读数消失只有一个原因——文档没要它; 若改成"不生产", 缺失就同时可能是文档决定, 也可能是代码分支漏了。
- `keep` 为 `nil` 与空数组同义, 都表示"全部保留", 因此文档补一个新组时不必先列出它的读数。
- 采样周期与刷新周期是两件事: `collectors.window.internal` 决定收集器多久采一次, `general.performance.refreshInterval` 决定面板多久读一次。读数离散, 面板看的是这份离散视图的当下切片。
- 采集失败不写入窗口: 写零会画成跌到底部, 那是收集器没有依据的断言。

## 细节

- `Metric.Value` 是 `any`: 百分比是一个数字, 磁盘流量是 `{read, written}`, 时间构成是 `{user, system}`。字段级结构固定, 值域开放, 因此新增一种读数不需要改动契约。
- `Group` 声明在 `domain/engine/performance` 与 `domain/service/performance` 各一份, 服务不 import 引擎——面板渲染的是服务词汇, 不依赖引擎包。
- 读数名以常量形式声明在 `domain/engine/performance`(`NameCPUTimes` 等), 由 `NamesOf(group)` 汇总。文档、常量、收集器三处对同一字符串拼写, 常量是唯一的交点。
- 文档结构为 `collectors` + `metrics`: 前者声明实现及其参数, 后者按组列出保留的读数并指向某个实现。这样关闭一个读数不必重述窗口形状, 换实现也不必改 reads 列表。
- `SetupPerformance` 内联了组名到构造函数的映射; 未实现的名字记一条告警后跳过, 使文档可以提前列出后续版本才有的组。
- 一个组一个收集器、一个收集器一个窗口: 同一拍的读数来自同两次系统调用, 面板不会把某个瞬间的百分比和另一瞬间的累计值并排显示。
- `cpu_times_percent` 的区间构成由收集器自行差分: gopsutil 的 `process.Process` 没有 `TimesPercent`, 那个接口属于整机 CPU。首拍无对比值, 返回零并附注释。
- `cpu_percent` 与 `memory_percent` 在前端挂 `MetricBar`, 其余只有数字——百分比是唯一有天然满量程的形态, 字节数与计数没有分母可画。
- `WindowCollector` 的容量与周期由 `WindowOptions` 传入; 容量变更会重建环并清空, 周期变更走 `adjust` 通道原地生效, 不丢已有读数。
- 窗口的 `Collect()` 返回最旧到最新, 与趋势的绘制顺序一致; 需要单值时读 `Latest()`, 不必反转整个切片。
- `performance service` 的 `Interval` 字段是 UI 刷新间隔(毫秒), 从 `general.performance.refreshInterval` 读, 不是采集周期。`Deps` 因此同时依赖 `Performance` 与 `Setting` 两个引擎。
- `History` 返回 `Turns [][]MetricDto` 而非拍平列表: 图表按 name 画一条线, 拍平后调用方得先按时间戳重新分组才能作图。
- 前端的刷新定时器不依赖当前组: 组名存在 ref 里, 切组只触发一次立即读取。若让定时器随组重建, 连续切组会把下一次刷新不断往后推。
- `disk_io_counters` 与 `net_io_counters` 是整机累计值, 不是进程级也不是速率。平台不在不提权的情况下把块设备与网络流量归因到进程; 要显示速率需要服务层保存上一拍做差分。
- `net_protocols` 的 TCP 取 `CurrEstab`, UDP 取 `InDatagrams`: `/proc/net/protocols` 没有统一的"当前套接字数"字段, 两个值语义不同, 面板如实呈现而不做换算。
- 磁盘组只保留 `disk_io_counters`。配置目录的体积与文件数曾作为读数存在, 因为与该组"设备流量"的语义不同源而被移除。
- `metric` 的 `History` 供未来图表使用, 当前前端只有 `Snapshot` 的消费者; 接口先就位, 接图表时不必再改契约。
