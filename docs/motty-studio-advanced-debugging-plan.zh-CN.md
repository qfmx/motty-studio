# Motty Studio 高级调试开发方案

2026-12-29 · DBG-01～05 已实现，DBG-06 有寄存器限制，DBG-07 禁用，DBG-08 部分验收 · Windows x64 / Go / Delve 1.28.0 / Viva

**当前状态**：[DBG-03～08 使用与实测](motty-studio-development.zh-CN.md#dbg-0308-高级调试)。下文保留原验收标准。Windows 上 Delve 1.28.0 异常退出时心跳目标未存活，不开放外部进程附加。

**首个交付目标：** 在 `main.go` 和 `sum.go` 分别设置断点，关闭再打开 Studio，启动调试后依次命中两处。切换文件不结束会话，删掉一个文件的最后一枚断点不影响另一文件。这个场景通过后，再接入条件、日志、表达式和写变量。附加进程单独验收，不让外部进程的生命周期风险阻塞其他七项功能。

本方案细化[总规划第八章](motty-studio-development-plan.zh-CN.md#第八章-多语言调试系统)，承接 [ST-011～013](motty-studio-development.zh-CN.md#st-011-dap-会话和事件处理) 和 [ST-014 评审](motty-studio-st-014-review.zh-CN.md)。工作区状态与文件切换在 M1 对接，八项能力按 M2 Go 调试目标验收。首版保持单个本地会话，不要求先实现多标签编辑器，不含远程附加、多会话、表达式调用函数或其他语言适配。

## 1. 实施前基线与改造边界

| 入口 | 现状 | 本次改动 |
| --- | --- | --- |
| [editor/debug.go](../internal/studio/editor/debug.go) | 编辑器持有断点，已跟踪编辑、撤销、IME 和实际绑定行 | 保留行迁移与绘制，用稳定 ID 将位置变化交给工作区；切换文档时投影对应文件的标记 |
| [workbench/debug.go](../internal/studio/workbench/debug.go)、[files.go](../internal/studio/workbench/files.go) | `breakpointLines()` 只读当前文档；`setDocument()` 会停止调试；每次启动重建 `debugState` | 将用户配置移出会话；按文件同步，区分浏览源码、修改源码和关闭工作区 |
| [dap/protocol.go](../internal/studio/dap/protocol.go)、[events.go](../internal/studio/dap/events.go) | 初始化能逐文件配置，但每项只有行号；运行期拒绝启动时未登记的路径 | 支持完整断点参数、动态新增来源、能力更新和按来源绑定 |
| [dap/session.go](../internal/studio/dap/session.go)、[inspect.go](../internal/studio/dap/inspect.go) | 已有暂停序号和查询白名单，`Inspect` 仅允许四种读取请求 | 增加类型化 `Evaluate`；`SetVariable` 单列为写操作，不能沿用可丢弃的读取任务 |
| [workbench/inspection.go](../internal/studio/workbench/inspection.go)、[inspection_view.go](../internal/studio/workbench/inspection_view.go) | 已按暂停、线程和栈帧管理变量树 | 复用展开与分页，增加 Watch、单次求值和修改后的刷新 |
| [delve/delve.go](../internal/studio/delve/delve.go) | `Config.Start` 只构建并启动一个包，传一个文件；DAP 核心已有 `Attach` 模式 | 启动接收多文件快照；另建本地附加入口，复用回连与握手，分开管理退出 |

改动集中在 `internal/studio`，不改原 Motty 的 `internal/workbench`。磁盘校验、进程枚举、DAP 收发均在窗口线程外执行，Viva 窗口线程只提交意图、接收结果与绘制。

## 2. 断点管理与持久化

### DBG-01 多文件断点统一管理

**使用与验收（2026-12-28）**

1. 打开已保存的源码，在行号旁单击或按 `Ctrl+F8` 添加断点。打开另一文件重复操作，进入 **Debug → Breakpoints**，按路径或行号搜索，点击 **Line N** 定位。**Edit** 修改请求行，单项可启停、删除。**File** 操作影响该文件，**All** 操作影响整个工作区，包括被搜索隐藏的条目；批量清除需二次确认。无 Delve 时也能使用面板。
2. 已配置 Delve 时，点击 **Back to Debug → Start Debugging**。调试范围内切换版本一致的 Go 文件不结束会话。暂停在其他文件时，点击 **Open Source** 跳转。调试中启停或删除断点会按文件同步，等待确认后才能继续或单步。
3. 启动时若其他来源失效，可选择 **Cancel** 返回面板处理，或 **Skip and Start** 仅本次跳过。重新打开内容已变的文件后，先核对断点位置，必要时编辑或删除越界项，再点 **Confirm Lines**。当前文档磁盘冲突仍阻止启动；不持续监控整个源码树。
4. [断点模型与同步](../internal/studio/workbench/breakpoints.go)在内存中使用规范文件路径和稳定 ID，面板优先展示相对路径。关闭项目及跨重启恢复见 [DBG-02](#dbg-02-断点持久化)，条件和日志编辑归 DBG-03。

[无头与真实工具用例](../internal/studio/workbench/breakpoints_test.go)包括同名文件隔离、保存与放弃、项目切换，以及真实 Delve 从 `main.go` 命中 `sum.go`，删空后者并动态加入、命中 `print.go`。在仓库根目录执行，确认真实工具用例为 `PASS` 而非 `SKIP`；不代替 Windows 原生桌面验收。

```powershell
$env:STUDIO_TEST_DLV = (Get-Command dlv -CommandType Application).Source
go test -tags dev ./internal/studio/dap ./internal/studio/workbench -run '^Test(Dynamic|Breakpoint|ReplaceBreakpoints|DelveMultiFile|DelveSkipInvalid)' -count=1 -timeout 180s -v
```

**设计约束**

在工作台增加工作区级 `BreakpointStore`，提供按文件查询、增删改、批量启停和导出快照。断点栏、快捷键与 **Debug → Breakpoints** 共用同一份数据。面板按相对路径分组，可搜索、定位、编辑、禁用、删除，支持按文件或全部启停、清空。批量删除前确认；不打开文件也能禁用断点。

分开保存三类状态：

- **用户定义**：稳定 `id`、工作区相对路径、从 1 开始的请求行 `line`、`enabled`、`kind`（`stop` 或 `log`）、可选 `condition` 和 `logMessage`。同文件同请求行只允许一项，通过编辑切换类型。`stop` 不带日志，`log` 必须有非空模板。
- **编辑位置**：沿用 `syncDebug` 的行迁移规则，提交文本变更后按 ID 更新请求行，删除整行移除对应项。取消 IME 预编辑不改变断点。未保存改动使用临时位置，保存后提交、放弃时恢复磁盘版本，另存为不静默迁移原文件断点。
- **会话绑定**：按会话、断点 ID 和文件修订号记录适配器 ID、实际路径及行号、验证结果、错误。实际行仅用于展示，不能覆盖请求行。结束会话后清除绑定，保留定义。禁用、待验证、已验证、拒绝和待核对分别显示文字与图标。

**文件切换规则**：在同一授权范围内打开另一份已保存、版本一致的 Go 源码时保持会话，重新投影断点和选中帧的执行行。暂停在其他文件时展示路径与“打开源码”，只在用户点击且路径通过校验后跳转。切换到范围外文件前提示将结束调试，允许取消；编辑源码、另存为、关闭项目沿用停止策略，附加会话改为断开。不得绕开未保存确认、外部冲突检查或语言服务解绑。

**同步规则**：

1. `SourceBreakpoints.Lines` 改为有序的 `[]SourceBreakpoint`，元素包含 `line`、`condition`、`logMessage`。统一迁移构造、复制、校验、编码、回包映射和测试。保持总量上限 1,024，按规范路径去重，单文件按请求行排序。
2. `Config.Start` 接收已保存文件版本与断点快照。启动前在后台逐文件复核 `CanDebug`、真实路径、磁盘版本和行号。未指定 `-debug-root` 时仅允许 `-debug-dir` 本目录，指定后才允许其授权树，维持非测试 `.go` 限制。当前文档冲突阻止启动；其他失效项列出原因，用户确认跳过或返回修正。
3. 保留 `initialize → launch/attach → initialized → 逐文件 setBreakpoints → configurationDone（若支持）` 时序。不能先等 `launch/attach` 最终响应。仅下发启用且受支持的项，按请求顺序关联回包，路径不符不标已验证。
4. 运行中新增文件时同步改造 DAP 的请求准入与 `bindBreakpoints`，允许第一次成功回包创建该来源。每次只发送变更文件的**完整有效集合**，最后一项删除或禁用必须发送 `breakpoints: []`。区分适配器自行创建的断点，避免按扁平列表偏移覆盖其他文件。
5. 保留单个在途更新，按路径合并待发修订。比较完整定义而非仅比较行号；旧回包不覆盖新编辑，完成后补发最新版本。同步完成前禁用继续和单步。单项 `verified=false` 显示原因；整批失败、超时或回包数量不符导致绑定未知时，按会话类型停止或断开并提示，不能假装删除成功。

### DBG-02 断点持久化

**使用方法**：打开项目文件夹或显式配置 Delve，在已保存文件上添加、移动或禁用断点。关闭项目、切换回来或重新启动 Studio 后，以相同范围打开，在 **Debug → Breakpoints** 查看。恢复时不自动打开源码、不运行调试器、不继承项目授权。点击 **Start Debugging** 后，Delve 重新验证启用的断点。

**本地文件与范围**

- 使用 Studio 现有用户配置目录。Windows 正式版为 `%APPDATA%\motty-studio\workspaces\<工作区键>\debug.json`，开发版的配置目录名为 `motty-studio-dev`。不在项目内写配置、不从仓库导入调试设置。
- 工作区键由规范根路径和范围模式共同生成。**Open Folder** 与同一路径的 `-debug-root` 共用目录树定义；仅传 `-debug-dir` 时独立保存该包目录的定义，不包含子目录。未选择范围、未命名文档、范围外文件仅保留内存标记。
- 保存相对路径、稳定 ID、请求行、启用状态和类型。每个有断点的文件只存一份已保存内容的 SHA-256 指纹。适配器 ID、实际绑定行、验证结果、变量、输出、进程信息、凭据和授权不写入。条件及日志字段为明文，不要写入秘密；仅在 DBG-03 协商到对应能力后下发。

**恢复和错误处理**

- 只读记录中列出的源码，恢复时总读取预算 64 MiB。文件缺失、内容变化、行号超出当前源码、无指纹或超出读取预算时保留定义并标为待核对。打开相应文件，修正行号后点击 **Confirm Lines**。不按文件名猜测重命名。拒绝绝对路径、越界路径、链接来源、重复 ID、重复位置与非法行号。
- 源码编辑中的临时位置不覆盖上次保存的位置，保存源码后才提交新行号和指纹。明确禁用或删除已有断点按稳定 ID 生效。**Clear All** 二次确认后清空当前工作区的持久化定义。
- 约 300 ms 合并一次异步写入，使用同目录临时文件和原子替换，切换项目或退出前等候最后一次写入。多个窗口竞争时使用短期独占锁，并在替换前核对磁盘基线。写入失败可从状态栏 **Breakpoint warning** 进入面板，排除问题后点 **Retry Save**。离开时可选择 **Stay** 保留内存修改，或 **Leave Without Saving** 放弃未写入的断点修改。损坏、未知版本或存在不安全路径的文件保留原样，不用空列表覆盖；修复后重新打开工作区。

**验收（2026-12-28）**：[存储实现](../internal/studio/workbench/breakpoint_storage.go)及[专项测试](../internal/studio/workbench/breakpoint_storage_test.go)。Windows 11 x64、Viva 无头工作台和 Delve 1.28.0 验证两份源码断点保存、关闭写入器并创建新工作台、显式启动后依次命中 `main.go` 和 `sum.go`。另测即时切换、关闭刷新、草稿隔离、坏文件、链接越界、写失败重试和多窗口冲突。重建工作台实例不代替 Windows 原生窗口手工重启验收。

```powershell
$env:STUDIO_TEST_DLV = (Get-Command dlv -CommandType Application).Source
go test -tags dev ./internal/studio/workbench -run '^Test(Delve)?BreakpointPersistence' -count=1 -timeout 180s -v
```

## 3. 条件断点与日志断点

**DBG-03**：保留单击和 `Ctrl+F8`；断点栏右键或面板“编辑”打开同一个表单，选择“暂停”或“输出日志”，可填写条件。空条件表示无条件。日志模板示例 `sum({a}, {b}) = {a+b}`。取消不产生修改，保存后立即同步该文件。

| 能力 | DAP 字段 | 通过标准 |
| --- | --- | --- |
| 条件断点 | `supportsConditionalBreakpoints` → `condition` | 样例依次调用 `sum(1,3)`、`sum(2,3)`，条件 `a == 2` 仅第二次暂停 |
| 日志断点 | `supportsLogPoints` → `logMessage` | 两次调用各输出一次，日志本身不产生用户可见暂停；同时配置上述条件时只输出第二次 |

能力取自 `initialize`，后续 `capabilities` 事件按出现字段增量合并。初始化阶段在 DAP 配置发送前就要检查；不支持任一必需能力时整项不下发，保留定义并说明原因，**禁止降级成普通断点**。条件判断和模板插值交给 Delve，不在客户端用暂停再继续模拟。保留 `output` 事件的可选来源与行号，复用有界控制台，不将所有 `stdout` 误标为日志断点。模板或表达式出错时展示适配器反馈，不自动继续真实暂停。

## 4. 暂停时的表达式与变量

### DBG-04 Evaluate Expression

**Debug → Evaluate Expression** 打开输入框，可带入选中文本；显示当前 goroutine、栈帧、表达式、类型和值，支持展开、复制与“添加到 Watch”。只在已配置、暂停且有选中帧时允许提交。

`Session.Evaluate(ctx, stopID, frameID, expression, context)` 发送 `evaluate`，手动求值用 `repl`，Watch 用 `watch`。解析 `result`、`type` 和 `variablesReference` 等分页信息。`supportsEvaluateForHovers` 仅针对悬浮求值，不能作为通用 `evaluate` 开关。适配器拒绝请求时在当前结果区显示错误，不中断其他查询。

首版只接受 Go 值表达式。手动与自动求值共用校验，拒绝 Delve 特殊命令 `call …`、`dlv …`、赋值及函数执行；允许字段、索引、算术、比较以及 `len`、`cap` 等明确允许的内建操作。用 Go 解析器检查语法与表达式节点，不把 `context=watch` 当成只读保障。

### DBG-05 Watch 监视表达式

在变量区增加 **Watch** 页，可添加、编辑、删除、禁用、手动刷新。表达式列表属于工作区，首版保留至关闭工作区，跨调试会话保留，不自动写盘。值和展开节点仅属于当前暂停帧。

- 暂停且选中帧就绪后、切换线程或帧后、变量修改成功后刷新。继续、单步或断开立即清空旧值和引用，保留表达式。切换到不存在 `a` 的调用帧时显示作用域错误，不沿用先前的 `a`。
- 在 `debugInspection` 上增加选择代次。结果须同时匹配会话、`stopID`、线程、帧和代次；Watch 还要校验条目 ID 与表达式修订号。处理快速 A→B→A 切换、编辑或删除期间的迟到响应。
- 建议首版最多 32 条、同时 2 个请求、单次超时 2 秒。错误逐条显示，不阻塞调试控制。复用变量树的分页、节点总量和深度限制，不在每帧绘制时轮询。

### DBG-06 运行时修改变量

变量行选择 **Set Value**，展示变量名、类型及原值，明确提示会改变目标程序。仅在 `supportsSetVariable` 为真且处于有效暂停帧时开放。首批验收整数、浮点数、布尔值及可写结构体标量字段；只读、名称被截断、无法确定父引用的节点禁止修改。Delve 1.28.0 的字符串赋值可能走函数调用路径，首版不开放字符串及任意表达式写入。

1. `variableNode` 保存原始名称和**父容器** `variablesReference`，不能使用叶节点自身的引用或截断显示名。传入 `setVariable {variablesReference, name, value}`，新值限匹配类型的字面量。
2. 在 DAP 会话增加独立写任务，发送前再次核验暂停序号。写入期间禁止重复写入、切帧、继续和单步，保留停止与断开。不得把写请求加入通用只读 `Inspect` 白名单。
3. 成功后丢弃旧变量引用，重新读取当前帧作用域、变量和 Watch，避免别名显示旧值。明确拒绝时保留原值并显示错误。超时或断线表示“结果未知”，不自动重试；若仍暂停，待确认写请求结束并重新读取后再允许下一次修改，否则要求结束会话。迟到结果不能更新新暂停帧。

## 5. DBG-07 从界面附加已有进程

**Debug → Attach to Process…** 只在没有活动会话且已显式配置可信 Delve 和源码范围时开放。首版仅 Windows 本机、当前用户有权调试的 Go 进程。后台枚举，支持刷新、按名称或 PID 过滤和手动输入 PID。显示进程名、PID、可执行路径和启动时间，不采集命令行或环境变量。排除 Studio 自身和本次工具进程，不自动提权。

1. 用户确认目标与源码根，提示附加会暂停目标、源码可能与二进制不一致。提交前复核 PID、创建时间、路径与权限；已退出、PID 被复用或无法核验时不附加。手填 PID 走相同流程。
2. `delve.Config.Attach` 复用本机回连，发送 `Mode: dap.Attach`，参数示例 `{"mode":"local","processId":1234,"stopOnEntry":true}`。不构建、不传启动参数、不创建目标二进制。复用断点配置和暂停检查；源码不可映射时只显示栈位置，不自动打开或标错行。
3. 工作台始终显示 `Attached · 名称 · PID`，**Stop** 和 `Ctrl+F2` 改为 **Detach**。附加不提供终止目标操作。关闭窗口、切换项目、配置失败和取消均走断开路径。支持 `supportTerminateDebuggee` 时显式传 `terminateDebuggee:false`，否则依照附加默认语义；目标自然退出按正常结束处理。
4. **先验证退出策略，再开放入口。** 当前 `transport.Close` 等待 300 ms 后关闭工具进程，不能直接视为安全分离。检查 Windows Job 与调试器异常退出对目标的影响。正常断开等待 Delve 确认；超时不能直接套用 Launch 强杀策略，保留恢复与再次断开入口，提示状态未知。用独立心跳样例验证目标继续运行、工具可回收。若崩溃或超时路径不能保证目标安全，附加入口默认关闭，独立记录阻塞原因。

## 6. 实施顺序与工作量

以下为单人熟悉现有 Go、Viva 与 DAP 代码的开发人日估算，各项包含对应单元和协议测试。DBG-08 只计跨功能联测与桌面验收，不含 M1 工作台整体开发或修改 Delve 上游的时间。

| 任务 | 前置 | 交付内容 | 人日 |
| --- | --- | --- | ---: |
| DBG-01 | ST-012、014 | 工作区断点模型、跨文件切换、动态同步与管理面板 | 4～6 |
| DBG-02 | 01 | 本地恢复、版本与路径核验、异常写入保护 | 2～3 |
| DBG-03 | 01 | 条件、日志、能力协商与编辑表单 | 2～3 |
| DBG-04 | ST-013 | 类型化求值、表达式校验、结果展开 | 2～3 |
| DBG-05 | 04 | Watch 列表、刷新队列与过期结果处理 | 2～3 |
| DBG-06 | 04、05 | 标量写入、操作互斥、变量和 Watch 刷新 | 2～4 |
| DBG-07 | 01、退出策略验证 | 进程选择、附加、分离、异常清理 | 4～6 |
| DBG-08 | 01～07 | 真实 Delve、Viva 无头、Windows 桌面回归与记录 | 3～5 |
| **合计** | | **单人约 5～7 个工作周，按每周 5 个开发日估算** | **21～33** |

建议拆三批交付：① DBG-01～03 完成断点管理；② DBG-04～06 完成暂停检查与修改；③ DBG-07～08 完成附加和整体验收。若两人投入，DBG-01 和 DBG-04 可并行；第一周安排 DBG-07 的异常分离验证，尽早决定是否需要更换工具版本或单独延期。

## 7. 验收与发布条件

- **断点回归**：新增双文件、两次调用样例。覆盖关闭文件后命中、重启恢复、同名不同目录、运行中首次新增来源、删空、只改条件、实际绑定行移动、禁用与批量清除。再测未保存放弃、撤销、输入法取消、外部修改、越界链接、损坏配置与并发写入。
- **表达式与变量**：复用[固定 sum 样例](../internal/studio/delve/testdata/sum/main.go)。第 6 行暂停时求值与 Watch `a+b` 均为 `5`；把 `a` 改为 `7` 后两处重新求值得 `10`，单步到第 7 行 `result=10`，继续后程序输出 `10`。另测非法值、只读项、快速切帧、写入超时和继续后的旧回包。
- **附加**：独立启动带调试信息的 Go 心跳样例，附加后检查帧、断点、Watch；分别在运行、暂停、附加中取消及关闭窗口时验证同一目标 PID 与启动时间不变、心跳恢复。再测拒绝访问、目标退出、适配器异常和断开超时。启动/停止与附加/分离各重复 20 次，核对本次创建的工具进程、连接与临时目录。
- **自动化**：假适配器覆盖缺能力、增量能力事件、乱序、拒绝、缺失回包；Viva 无头覆盖输入焦点、快捷键与面板切换。真实工具测试显式设置 `STUDIO_TEST_DLV`，检查每条 `PASS`，`SKIP` 不算通过。原生 Windows 另测右键菜单、中文输入、缩放和关闭流程。

实施后从 Motty 仓库根目录执行基线与新增测试，新增真实用例沿用 `TestDelve` 前缀：

```powershell
go test ./internal/studio/... -count=1
$env:STUDIO_TEST_DLV = (Get-Command dlv -CommandType Application).Source
go test ./internal/studio/delve ./internal/studio/workbench -run '^TestDelve' -count=1 -timeout 10m -v
```

发布前将版本、复现步骤、实测和未通过项补入[开发记录](motty-studio-development.zh-CN.md)。错误源码绑定、旧帧数据覆盖、写错变量、用户配置丢失、误杀附加目标或调试器残留均阻断对应能力发布。本文仅描述计划，不替代验收记录。
