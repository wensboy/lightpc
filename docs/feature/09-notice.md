# 09 - notice

> 核心目的: 通知的发布、排队与展示.
>
> ai agent 只能同步追加到末尾的 `## 细节` 段下.

## 对象与接口

| 类型 | 位置 | 说明 |
|---|---|---|
| `Level` | `domain/engine/notice` | 五级: `info` / `success` / `fail` / `error` / `warn`; 决定图标与色调 |
| `Record` | `domain/engine/notice` | 引擎持有的一条通知: id / level / title / content / source / timestamp |
| `Input` | `domain/engine/notice` | 调用方提交的内容, id 与 timestamp 由引擎填 |
| `Client` | `domain/engine/notice` | `Notify` / `History` / `Remove` / `Clear` |
| `Notice` | `engine/notice` | 固定长度环 + 事件广播 |
| `NoticeClient` | `domain/service/notice` | `History` / `Send` / `Clear` / `Remove` |
| `NoticeItemDto` | `domain/service/notice` | 面板一行 |
| `NoticeHistoryDto` | `domain/service/notice` | `Items` + `Limit` + `LeftEdge` + `Summary` |
| `NoticeSummaryDto` | `domain/service/notice` | `Total` + `Fail` + `Error` + `Warn`, footer 的四格 |

引擎与服务各持一份 `Level`, 服务不 import 引擎: 面板渲染的是服务词汇, 引擎换实现不该牵动它。

```go
record, err := notices.Notify(notice.Input{
	Level:   notice.LevelWarn,
	Title:   "配置已重载",
	Content: "三个 layer 合并完成",
	Source:  "setting.engine",
})
```

## 逻辑

```
任意模块 → engine.Notify(input)
  ├─ 校验 level 与 title
  ├─ 分配 id 与 timestamp
  ├─ 先入环(FIFO, 满了丢最旧)
  └─ 后发 EventNoticeSend
        └─ engine bus → EngineOpaqueEvents → app bus → UiEvents → webview
              └─ useWailsEvent → store.accept → toast + sheet 即时出现

面板打开 → service.History()
  ├─ 取引擎环(新→旧)
  ├─ 过滤 id <= clearedAt
  ├─ 截到 general.notification.history 条
  └─ 顺带算出 Limit / LeftEdge / Summary
```

- 先存后发: 事件到达时环里已经有这条, 前端收到推送后立刻读历史不会缺一条。
- `Clear` 抬边界而不删记录: 记下当前最大 id, 之后 `History` 跳过 `id <= 该值` 的一切。删可见 id 会让窗口外那些旧的下一拍补位。
- 前端 `accept` 直接追加推送的那条, 并安排一次延迟读取把窗口对齐; 推送只保证"有一条新的", 不保证"窗口现在是什么"。

## 注意点

- 环由引擎持有, 上限 `default.runtime.engines.notice.buf`(代码默认 256, 当前文档配 1024); 面板窗口由服务持有, 取自 `general.notification.history`。两者是不同的量: 环是存储, 窗口是展示。
- `clearedAt` 是进程内状态, `Init` 时归零——重启后环里有什么就显示什么, 与日志视图的行为一致。
- 勿扰只影响 toast, 不影响记录: 关掉提示不等于丢掉历史, 面板里仍能看到。
- `Summary` 由服务算而不是前端: 列表被窗口截断时, 前端数一遍会得到"窗口内"的数字, 而 footer 要的是这份答案自己的构成。

## 细节

- 环满时淘汰最旧一条, 与终端的滚动缓冲区一致; 内存占用因此有上界, 与运行时长无关。
- 五级映射同时存在于引擎与服务两侧, `Level.Known()` 在两侧各有一份实现, 用于拒绝界面画不出来的级别。
- 引擎 `Notify` 对空 title 与未知 level 返回 `error::engine.notice::invalid_argument`, 不入环也不发事件——一条无法展示的通知会污染环。
- 事件负载是 `Record` 本身, 不带 `Dto` 后缀: 引擎不知道界面的存在, 只广播它存下的东西。
- `History` 的过滤在截窗之前: 边界之下的一切无论是否装得下都不可见; 若先截窗再过滤, 列表一缩短旧的就会挤回来。
- `LeftEdge` 是窗口起点 id, 空列表时为 0。前端据此判断"还能不能往左"——这个值要由服务算, 环里有多少条不是界面能看到的信息。
- 服务 `Remove` 接受 id 列表, 单条删除与批量删除共用一条路径; 物理删除只用于明确指名的那条, 清空走边界。
- `Clear` 返回被覆盖的条数, 前端不据此做判断, 只用于日志; 它读的是环里最大 id, 不是窗口最大 id——清空意味着"这一批及更早的都不再出现"。
- `Send` 让前端也能发通知, 与后端模块走同一条 `Notify` 路径, 因此 toast 的样式、事件与历史行为在两侧一致。
- 前端 `scheduleRefresh` 用 400ms 防抖把一串推送合并成一次读取, 避免密集通知把面板打成每秒几十次调用。
- level 的图标与色调单独成表(`config/noticeLevel.ts`), 引擎发来的字符串作为键; 新增一级时只改这张表与 locales。
- toast 与面板条目共用同一张 level 表, 但排版不同: toast 的 title 单行截断、content 最多三行、source 单行截断; 面板条目折叠时三行各自截断, 展开时 title 与 content 自然换行。source 在两处都保持单行, 它是标识而不是正文。
- `fold` 控制同时堆叠的 toast 数, 传给 `Toaster` 的 `visibleToasts`; sonner 默认值是 3, 因此不显式传时改这个设置不会有任何效果。
- 设置项 `general.notification` 的六项: `doNotDisturb` / `history` / `fold` / `duration` / `position` / `availablePositions`; 后两项一个约束另一个的取值, `position` 的 `x-options.from` 指向 `availablePositions`。
- `duration` 声明 `x-units: ["s","m","h"]`, 否则设置面板不会渲染单位组件, 用户无法选择秒/分/时。
- 通知面板的空状态只显示一行 `No notifications`, 不带图标与说明: 在 384px 宽侧栏里, 图标与解释只会把那句话推得更远。
- 条目与 toast 的 source 都带原生 `title` 属性, 因为截断之后没有别的方式读到完整值。
