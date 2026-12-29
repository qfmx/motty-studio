# ST-028 · 工作台界面与 M1 验收记录

2026-12-29 · Windows 11 x64 · **验收进行中，未签署 M1 发布。**

测试对象为 `1b520fde` 上的 ST-028 工作树，Viva `cd9aa317`，Go `1.27.5 windows/amd64`，gopls `v0.25.0`，Delve `1.28.0`。机器为 Intel Core i5-1135G7，8 逻辑线程。默认工作台用 1250×780 逻辑像素，测试驱动沿用 1080×680；渲染检查另设 1440×900、1918×1038 和 680×440。

## 可复现演示

1. 新建空配置并启动开发版。通过左侧 **Open Folder** 选择含中文、空格的测试项目，保留 **Restricted**。不要对不熟悉的项目授予信任。
2. 在项目树中打开两个同名文件，核对标签父目录。用 `Ctrl+Shift+F` 查找未保存内容，进入结果，`Ctrl+R` 替换后撤销。用项目树的 **Rename / Move** 移动包含草稿的目录。外部改写另一个文件后选 **Save Copy**，核对外部文件未被覆盖。
3. `Ctrl+\` 在另一栏打开当前文件。分别点击两栏的代码，跨栏编辑、撤销，全部保存，关闭一栏。选择 **Structure** 中的函数名，检查光标定位。缩小到最小宽度，使用栏内下拉切换标签；放大后右侧面板按偏好恢复。
4. 保存并退出。从标题栏的项目选择器打开最近项目，验证两个视图、选区、顺序、光标与滚动位置。重启时不继承授权，不重启终端或调试器。
5. 另用可信的测试工程，选择 **Trust Once**，在 **Go tools** 中配置本机工具并重新检测。启动两条终端，隐藏和恢复底部工具窗；重启语言服务，关闭项目后检查所属进程和端口。

## 自动化范围

- [跨功能验收](../internal/studio/workbench/acceptance_test.go)：新配置拒绝信任、项目搜索、中文替换及 CRLF 保存、最近项目重开、两个同名文件的延迟保存与冲突另存、取消项目切换、双栏共享一份 LSP 生命周期，以及文件丢失、未知会话版本、项目根被替换后的安全降级。
- [异常退出与编辑测试](../internal/studio/workbench/milestones_test.go)：子进程留下两份已提交快照和一份不完整的临时文件后异常退出；复核原文件、恢复状态和已变化文件的副本保护。这不等于在任意文件系统写入指令上注入断电。
- [界面测试](../internal/studio/workbench/appearance_test.go)：覆盖顶部菜单、结构导航、工具权限、视口变化。可选的 `TestST028Appearance` 由 Viva Windows Direct3D 离屏渲染器生成 12 张截图，覆盖项目选择、文件菜单、空白草稿、深浅主题、Go 工具、终端、宽屏和小屏分栏。最终一轮 `headless.CheckLayout` 未报告文字遮挡或越界。截图用测试项目生成，不读取用户目录中的项目。
- [Windows 专项](../internal/studio/workbench/acceptance_windows_test.go)：对工作集和 GC 后堆分别计数。进程用例单独执行，将自身放到新的 Windows Job Object；只统计该作业的存活子进程，以及当前测试进程持有的 IPv4 TCP 监听端口。不会按进程名停止系统中的其他工具。切换的是 PATH 与显式指定的同一套 Go SDK，不代表已验证两个不同版本的 SDK。

## 重跑方式

从 Motty 根目录、已准备依赖缓存的独立 PowerShell 会话执行。设置临时目录的长路径，避免 Windows 8.3 别名影响路径身份断言。真实工具仅使用本地已安装版本。请分别记录每条命令的退出码，单独运行进程计数与延迟测量，不要用最后一条命令的成功覆盖之前的失败。

```powershell
$env:TEMP = Join-Path $env:LOCALAPPDATA 'Temp'
$env:TMP = $env:TEMP
$env:GOTOOLCHAIN = 'local'
$env:GOPROXY = 'off'
$env:GOWORK = 'off'
$logs = Join-Path $env:TEMP ('studio-st028-' + [guid]::NewGuid().ToString('N'))
$shots = Join-Path $logs 'screenshots'
New-Item -ItemType Directory -Path $shots -Force | Out-Null

go vet ./...
go vet -tags dev ./cmd/studio ./internal/studio/... ./internal/workbench
go run github.com/vivaui/viva/tools/appaudit ./cmd/... ./internal/...
go test -p 5 ./... -count=1 -timeout 5m | Tee-Object "$logs/repo-final.log"
go test -tags dev ./cmd/motty ./internal/datadir -count=1 -timeout 180s
go test -tags dev ./internal/studio/workbench -run '^$' -bench '^BenchmarkST006Interaction$/^100KiB$' -benchtime=100x -count=1 | Tee-Object "$logs/benchmark-final.log"

$env:STUDIO_TEST_SCREENSHOTS = $shots
go test ./internal/studio/workbench -run '^TestST028Appearance$' -count=1 -v | Tee-Object "$logs/image-check.log"
Remove-Item Env:STUDIO_TEST_SCREENSHOTS
$env:STUDIO_TEST_GOPLS = (Get-Command gopls -CommandType Application).Source
$env:STUDIO_TEST_DLV = (Get-Command dlv -CommandType Application).Source
$env:STUDIO_TEST_TABS_100 = '1'
$env:STUDIO_TEST_TREE_10K = '1'
$env:STUDIO_TEST_SCALE = '1'
$env:STUDIO_BENCH_HEAP = '1'
go test -tags dev -p 2 ./cmd/studio ./internal/studio/... ./tools/studiobench -count=1 -timeout 10m -v | Tee-Object "$logs/dev-verified.log"
$env:STUDIO_TEST_MOTTY = '1'
go test -tags dev ./internal/studio/workbench -run '^TestST014MottyWorkspace$' -count=1 -v -timeout 14m | Tee-Object "$logs/motty-integration.log"
$env:STUDIO_TEST_PROCESSES = '1'
go test -tags dev ./internal/studio/workbench -run '^TestST028ProcessAccounting$' -count=1 -v -timeout 7m | Tee-Object "$logs/process-final.log"
```

`TestST014MottyWorkspace` 使用本机两个 Git 索引的隔离导出作为被调试项目，Studio 测试程序本身从当前工作树编译。`STUDIO_TEST_PROCESSES` 只应对单独的测试进程设置。默认与开发版各自的日志位置见[启动说明](motty-studio-development.zh-CN.md)。本轮原始测试日志保存在当前会话的 `st028` 临时目录，未把本机路径、截图或构建产物加入仓库。

## 核验结果与限制

- **构建与静态检查**：默认版和 `-tags dev` 的 Windows GUI 可执行文件构建通过。`go vet ./...`、开发版组件 vet、Viva `appaudit`、`git diff --check` 和变更 Go 文件的 `gofmt -l` 检查通过。原版 `cmd/motty`、`internal/datadir` 的开发版测试通过。开发版临时 ZIP 包含 x64 ConPTY、OpenConsole 和许可文件，已按仓库 NOTICE 核对文件摘要并检查 ZIP 完整性，未验证完整安装、签名和升级流程。
- **布局回归修复**：旧项目按钮固定宽度导致文字被切掉，树中叶子节点的弹性占位把文件挤到了面板中间。改为固定图标缩进和独立项目下拉后，在最小宽度检查所有工具按钮相对于面板左右边界的位置。新菜单的 Edit 与断点及 Watch 行的 Edit 曾有同名可访问性控件，改为独立的菜单名称后，两条交互用例均通过。小窗口设置项移出可视范围的问题已通过缩短菜单、调整行高解决。
- **时延**：最终 UI 的 100 KiB 文档，输入、撤销、连续滚动各 100 次，P95 分别为 22.99、29.36、13.34 ms。输入最大 38.59 ms，撤销最大 74.90 ms，滚动最大 28.66 ms。隔离 Motty 工程从未保存选择器到首次诊断 73.72 s，预热后直接 RPC 与快捷键到列表各 100 次，P95 分别为 236.64、286.34 ms。测量包括 Viva 无头重绘，不将该结果视为原生显示延迟。测试机同期有其他回归任务，这组数字用于核对门槛，不可直接与空载机器相减推导界面改动的成本。
- **原生与离屏界限**：改版前用隔离 Windows 原生窗口复现项目栏截字问题，并通过 UI Automation 观察同一文件的两个编辑器。改版后以临时 Go overlay 仅指定独立配置和测试项目，启动 1250×780 的原生 Dev 窗口，确认恢复双栏 `main.go` 和 Structure；切到 Go tools 后 UI Automation 确认 `Detect & restart` 在未授权时禁用。系统关闭请求后日志确认 `exiting normally`。其余截图为离屏渲染，不替代人工复验。中文输入法候选窗、跨屏 DPI、系统主题热切换、原生目录选择器、回收站交互和长时间 GPU 呈现仍待桌面复验。当前机器 `CGO_ENABLED=0` 且无 GCC，`-race` 未运行。

### 全仓对照

第一次全仓命令达到外部 12 分钟时限，结果不完整。随后使用长临时目录并限制并发，完整启动 `go test -p 5 ./... -count=1 -timeout 5m`。修复菜单名称后重跑，`repo-final.log` 记录 **134 个包通过、21 个无测试文件、10 个非 Studio 包失败**。全仓退出码为 1，`internal/workbench` 包超时，尚未执行完该包全部用例。真实 Delve 联测中 `TestDelveInspection` 发现参数 `b` 在默认窗口不可见。调试区现按上下文预留最少 178 个逻辑像素，不改变其他工具窗的用户分隔比例。该局部调整后单独复测了真实参数显示、分隔条、默认版 Studio 与静态审计，未用 Studio 通过结果替换全仓的失败结论。

对照使用 `git archive 283281b3` 的干净副本和同一版本的 Viva，在同一 Windows 主机上单独重跑 [ST-014](motty-studio-st-014-review.zh-CN.md) 的 11 个失败包，`baseline.log` 中 11 个包均有失败。候选版出现的 29 个失败顶层测试名称均在该对照中出现。两次负载和临时路径拼写不同，不能推断耗时相同，包级超时也不能说明未运行的测试是否通过。候选版和旧版在超时时分别正在运行 `TestCrossHostCopyFinishesAfterSwitchingTabs` 和 `TestRDPReconnectKeepsThePaneSize`；这两个用例在候选版单独复跑均通过（`timeout-retest.log`）。

| 范围 | Windows 对照和处理 |
| --- | --- |
| `cmd/motty-relay` | 连接错误文本返回 `remote operation failed`，不符合 `connection refused` 等预期。需要在原应用的错误归类中复查。 |
| `internal/knownhosts`、`internal/sftpclient` | 新建文件和符号链接写回后的权限不满足断言；需区分 Windows 和 Unix 文件权限语义。 |
| `internal/rdpcore` | 连接重置后的 TLS 回退和不降级断言失败，保留原安全断言。 |
| `internal/rdpcore/protocol/rdpdr` | 隐藏文件属性判定、清理时 Windows 目录被占用。需在该包核对属性及句柄生命周期。 |
| `internal/remotetools` | CIM、端口枚举和 `/bin/sh` 用例失败；未改写远端命令或绕过验证。 |
| `internal/sessionlog`、`internal/websession` | 目录中包含 `?`、SFTP 文件路径重复拼接盘符，需分别检查路径构造。 |
| `internal/workbench` | 本地请求返回 401、SFTP 路径错误及 5 分钟包级超时。此包属于原 Motty，与 `internal/studio/workbench` 不同。 |
| `tools/releaseprep` | 夹具的 `docs/releases/0.1.7.md` 被判为未跟踪文件。保留发布前的工作树清洁检查。 |
| `internal/ai/cli` | 对照出现超时；本次最终全仓运行通过，未据此声明间歇问题已修复。 |

### 真实工程和资源

- `TestST014MottyWorkspace` 在隔离副本中通过，验证未保存补全、到 Motty、Viva 和本地依赖的 F12 跳转、取消编译、重新启动并在 `paintCodeEditor` 命中断点、继续运行和正常退出。
- `TestST028ProcessAccounting` 通过。双终端和 gopls 项目关闭后，子进程、测试进程的 IPv4 监听端口均为 0。另做 10 轮各一次继续运行至正常结束、一次主动停止的真实 Delve 会话。10 个轮末计数均为 0/0，最后一次作业累计 432 个进程，仅测试宿主仍活动。没有对无关进程执行清理操作。

### 最终复测

- 默认版 Studio、`cmd/studio` 和 `tools/studiobench` 测试通过。开发版启用真实工具、三轮百标签、万文件目录、内存和首屏测量后复跑通过。按顶层测试名去重，默认版、开发版、真实 Motty 与进程计数四份日志合计 206 个通过，所有跳过的可选测试均在另一个对应场景中执行通过。默认版与开发版分别见 `default-verified.log`、`dev-verified.log`。
- Viva 无头欢迎页 47.25 ms。100 KiB 首次 / 再次打开 32.92 / 44.69 ms；10 MiB、10 万行 717.66 / 716.97 ms；本地 1 万条目的目录首次可浏览 / 刷新 76.00 / 57.80 ms，展开后取消通过。测试文件刚在本机生成，未清空 Windows 文件缓存，首次打开不可视为物理冷盘结果。
- 三轮各开关 100 个标签，关闭后均只保留一份新建空文档，0 个已命名文档、0 个待处理磁盘扫描、0 个 LSP 覆盖文档，测试期间复用一条语言服务。轮末仍持有工作台的单个轮询计时器引用，并非每个标签各持有一个监听器。GC 后 Go 堆分别为 55,979,832 / 54,653,160 / 54,781,896 字节；测试宿主工作集分别为 128,372,736 / 117,735,424 / 105,664,512 字节。
- 小型 Go 工程预热后 100 次 RPC P95 为 3.54 ms，按键至列表 P95 为 12.48 ms。隔离 Motty 工程及进程计数在调整调试面板最小高度前通过；高度调整后的真实 Delve 检查包括参数显示、上下栈帧和单步。
