# ST-014 · Motty Studio M0 集成评审

2026-12-28 · Windows 11 x64

**建议有条件进入 M1 基础工作台开发，保留 Viva。** 两个 Go 工程均在同一个 Studio 工作台实例中完成编辑、未保存补全、保存、构建、运行和断点调试。10 MiB / 10 万行样例已走通正式文档路径。结论适用于技术选型和 M1 排期，不是桌面发布批准。原生输入法、跨屏缩放和 GPU 呈现仍需单独验收。若发现保存丢失、错误源码映射或进程残留，按[决策规则](motty-studio-development-plan.zh-CN.md#m0-决策规则)阻断发布。

## 验证对象

- 机器：Windows 11 Pro `10.0.26300`，Intel Core i5-1135G7，8 逻辑线程，31.75 GiB 内存，Intel Iris Xe 驱动 `32.0.101.7092`，主屏 1920×1080。工作台使用 Viva 无头驱动，1080×680 逻辑像素；被调试的 Motty Dev 使用 `vivahead`，1400×900，比例 1。没有用屏幕分辨率推断系统缩放。
- 基线：原版对照为 Motty `283281b38071babb0e04bd8b27b312cb977972b4`，最终同窗演示使用 `bd4394d80f8998fe12035370b3fc30be439122c4` 的本地索引导出目标，运行带 `-lsp-source` 改动的 Studio 工作树。两个版本的 `cmd/motty`、`internal/workbench`、`go.mod`、`third_party` 相同。Viva 为同级 `../viva`，提交 `cd9aa3176439f87c40c750761fbe82dedf08c5d6`，本轮未改动。
- 本地工具：Git `2.56.0.windows.3`、Go `1.27.5`（`windows/amd64`、`CGO_ENABLED=0`）、gopls `v0.25.0`、Delve `1.28.0`。gopls 和 Delve 是显式选取的外部工具，不随产品打包，本次验证不等于完成再分发许可审查。Java `1.8.0_231` 仅为本机 PATH 记录，未运行 Java 工具链。

## 可重复的演示

### 自动验收

使用可信、相邻的 Motty 和 Viva Git 工作区，先准备好依赖缓存。在 Motty 根目录另开 PowerShell，使用完整临时路径，避免 Windows 8.3 短目录名影响路径身份检查。

```powershell
$env:TEMP = Join-Path $env:LOCALAPPDATA 'Temp'
$env:TMP = $env:TEMP
$env:STUDIO_TEST_GOPLS = (Get-Command gopls -CommandType Application).Source
$env:STUDIO_TEST_DLV = (Get-Command dlv -CommandType Application).Source
$env:STUDIO_TEST_MOTTY = '1'
go test -tags dev ./internal/studio/workbench -run '^TestST014(Small|Motty)Workspace$' -count=1 -timeout 14m -v
```

[组合测试](../internal/studio/workbench/motty_integration_windows_test.go)通过 `git checkout-index` 将两份**索引**导出到新临时目录，不读取未跟踪配置，不在原项目写入测试修改，也不会自动包含未暂存改动。工具子进程使用临时 HOME、USERPROFILE、APPDATA、LOCALAPPDATA 和独立的 `MOTTY_DATA_DIR`，复用本机 Go 构建与模块缓存。测试禁用代理下载和工具链自动切换，不新建 `go.work`。不会连接 SSH 主机、读取已有会话或导入 Motty 配置。缺少显式测试开关时，真实工具用例会跳过；请核对 `-v` 中的 `PASS`，不能把 `SKIP` 当通过。

1. **`sum` 模块**：在未保存状态将 `fmt.Println` 截成 `fmt.Printl`，等待类型诊断，使用真实 gopls 补全恢复原调用并保存。启动 Delve，在 `sum` 中读取 `a=2`、`b=3`，单步后读取 `result=5`，继续后退出码 0，变量引用清空。另由 [ST-013](motty-studio-development.zh-CN.md#st-013-栈帧作用域和变量) 验证调用方 `answer=5`。
2. **Motty 工程**：在 `cmd/motty/main.go` 将 `ParseLocalTerminalLaunch` 截成 `ParseLocalTerminalL`，补全并保存。F12 到 `internal/workbench/local_launch_args.go`；回到入口，对 `app.RunApplication` 跳到 `../viva/app/application_native.go`；从 `internal/knownhosts/parse.go` 的 `ssh.ParsePublicKey` 跳到 `third_party/golang.org/x/crypto/ssh/keys.go`。另用 `go list -m` 核对 Viva、x/crypto、utls、hwmediacodec、mediaformat 五项本地替换。没有把模块目录解析当作五次 F12 验证。
3. **真实调试**：打开 `internal/workbench/file_code.go`，在 `paintCodeEditor` 中 `m, code := d.owner.messages.FileWindow, d.owner.messages.CodeEditor` 设断点（本次第 214 行）。首次启动等到 Go 创建编译工作目录，再点 Stop；复查临时目录和工作台状态。再次启动，编译的是 `cmd/motty`，标签 `dev,vivahead`，不是替代该程序的测试桩。
4. 实际 Motty 进程使用临时目录中的本地 CMD 和测试文本。通过 Viva 行协议点击 **Files: browse this computer**、选择 `st014.txt`，点击内置 **Open**。命中 `workbench.(*fileDocument).paintCodeEditor`，工作台显示正确文件、行和首批 32 帧。移除绘制断点、继续，核对 `File preview and editor` 窗口、退出码 0、调试临时目录已清理且 gopls 仍 Ready。另一次独立启动已通过截图确认编辑器显示测试文本。

### 桌面复现路径

以下是供人工复核的步骤，和上面的自动化证据分开。新临时目录只放两份可信索引；不要把含有其他工程、凭据或个人文件的上层目录整体授权给语言工具。

```powershell
$base = Join-Path $env:LOCALAPPDATA ('Temp\studio-review-' + [guid]::NewGuid().ToString('N'))
$tree = Join-Path $base 'src'
$project = Join-Path $tree 'motty'
$roaming = Join-Path $base 'roaming'
New-Item -ItemType Directory -Path $tree,$roaming | Out-Null
git checkout-index --all "--prefix=$project/"
if ($LASTEXITCODE) { throw 'Motty export failed' }
git -C ../viva checkout-index --all "--prefix=$tree/viva/"
if ($LASTEXITCODE) { throw 'Viva export failed' }
$gopls = (Get-Command gopls -CommandType Application).Source
$dlv = (Get-Command dlv -CommandType Application).Source
$old = $env:APPDATA
try {
    $env:APPDATA = $roaming
    go run -tags dev ./cmd/studio -gopls "$gopls" -lsp-root "$project" -lsp-source "$tree\viva" -dlv "$dlv" -debug-dir "$project\cmd\motty" -debug-root "$project" -go-tags dev "$project\cmd\motty\main.go"
} finally { $env:APPDATA = $old }
```

按上述步骤验证补全和 F12。再用 Open 选择副本中的 `internal/workbench/file_code.go`，在目标行按 `Ctrl+F8`、`Shift+F9`。Motty Dev 打开后用本地终端的文件面板选中一份无敏感信息的测试文本，点击 **打开**，不要使用系统编辑器。命中后移除断点，按 `F9` 继续或 `Ctrl+F2` 停止。手工启动只临时切换配置目录，不是沙箱；自动化使用更严格的测试环境。`-debug-root` 只扩大可设断点的源码范围，`-debug-dir` 仍固定启动包，`-lsp-root` 独立授权。

## 故障恢复与未通过样例

| 场景 | 结果与处理 |
| --- | --- |
| 本地修改与外部改写冲突 | 保存被拦截，比较后可另存副本；原文件仍是外部版本。包括相同修改时间的内容变化。 |
| gopls 被中断 | 只关闭测试持有的进程；新连接重发未保存版本，`documentSymbol` 再次读到 `onlyInMemory`，旧连接失效，磁盘未变。 |
| 服务连续启动失败 | 可控服务耗尽两次重启预算后，带中文、emoji、组合字符的草稿仍可编辑、撤销、保存，回读保留 CRLF。 |
| 首次跨模块 F12 | 8 秒时 Viva 定义查询超时，改为 45 秒后共同父目录方案仍有一次跳转 `third_party` 超时。最终固定 `-lsp-root` 为 Motty 模块，只用 `-lsp-source` 允许打开 Viva 定义，不同步其草稿。保留 45 秒查询上限、失焦取消及来源校验；最终三次跳转通过。 |
| 大工程冷构建 | 单独构建带符号的 Motty Dev 用时约 123 秒，原 60 秒启动预算不足。Delve 启动上限改为 5 分钟，不延长普通查询。 |
| 编译期间停止 | 原先 2.409 秒后报 `DAP disconnect timed out`。现在仅在本地独占的 launch 尚未收到 `initialized` 或成功回包时关闭所拥有的传输和进程树，实测停止 318 ms。已配置会话和 attach 仍用正常断开协议。 |
| 调试中关闭或修改 | 启动中关闭、运行中关闭、暂停后编辑均回收会话；修改保留在缓冲区，清除旧标记与变量。M0 为单文档模型，此处验证的是换文档与关闭工作台，尚无独立项目关闭命令。 |
| 多模块离线加载 | 临时合成 `go.work` 使 Go 需要当前缓存没有的完整模块图，出现 `module lookup disabled by GOPROXY=off`。移除合成工作区，保留项目原有 `replace`，没有放宽工具联网权限。 |
| 真实桌面 | 本轮桌面自动化提供方两次返回 `desktop provider timed out after 30000ms`，未验证新的原生 10 MiB 首屏、系统拼音候选窗、跨屏 DPI 和 GPU 呈现。不能用无头耗时替代。 |

连续调试检查使用 `TestDelveWorkspace` 重复 10 轮，每轮一次正常继续退出、一次主动停止。Windows 外层 Job Object 统计整个测试进程树，10 个轮末采样均为 0 个剩余子进程，测试进程所属 IPv4 TCP 监听端口均为 0；测试程序退出后作业内累计 251 个进程，活动进程为 0。只统计本次运行，不按进程名清理机器上已有的工具。

## 回归范围与复现

`go vet ./...`、开发版 `go vet`、Viva 窗口线程审计、原 Motty 入口和数据目录开发版测试均通过。Studio 默认版、带真实工具的开发版及 `tools/studiobench` 通过。完整 Windows `go test ./... -count=1 -timeout 5m` **未通过**：131 个包报告 `ok`，11 个非 Studio 包报告 `FAIL`，其中两个触及包级超时。第一次离线 vet 缺 `github.com/creack/pty@v1.1.24` 与 `github.com/gorilla/websocket@v1.5.1`，按已有 `go.sum` 补齐这两个公开模块后离线重跑通过；没有更新 `go.mod`、`go.sum`。

| 失败包（相对模块路径） | Windows 首轮现象 |
| --- | --- |
| `cmd/motty-relay` | `TestSyncRelayExplainsConnectionFailures` 收到 `remote operation failed`，预期 `connection refused`。 |
| `internal/ai/cli` | 取消和模型发现超时；包计时达 5 分钟。 |
| `internal/knownhosts`、`internal/sftpclient` | 文件权限与测试要求的 Unix 权限不一致。 |
| `internal/rdpcore`、`internal/rdpcore/protocol/rdpdr` | Windows 连接重置未按预期归类；隐藏属性和临时目录被占用。 |
| `internal/remotetools` | 包含 `/bin/sh` 不存在及 Windows CIM 用例失败。 |
| `internal/sessionlog`、`internal/websession` | 路径含 Windows 不允许的 `?` 或重复拼接盘符。 |
| `internal/workbench` | 回环接口 401、SFTP 路径和符号链接权限断言；包计时达 5 分钟。 |
| `tools/releaseprep` | 固定测试仓库的发布说明被判定为未跟踪文件。 |

**旧版对照**：在未引入 Studio 的 `283281b3` 隔离副本，设置 `GOWORK=off`，使用 `go test -p 2` 对上述 11 个包各选一个失败用例重跑。除 `internal/ai/cli` 外的 10 个包各复现至少一个同类失败。`TestRuntimeCancellationReapsPromptly` 在旧版单跑通过，当前树的该用例和 `TestDiscoverModelsFailureIsBoundedAndSanitized` 单跑也通过。不能把整包超时、401 等未单独复现的现象全部认定为旧问题。未修改原应用测试或降低断言，整仓结果仍为失败。最终增加导航目录后复跑了 Studio 默认版、开发版、全仓静态检查和审计，未再次执行整仓动态测试。

以下命令在准备好缓存的新 PowerShell 中运行，避免把真实项目开关意外带进全仓回归。涉及本机外部工具的用例使用上方相同的绝对路径。

```powershell
$env:TEMP = Join-Path $env:LOCALAPPDATA 'Temp'
$env:TMP = $env:TEMP
$env:GOPROXY = 'off'
$env:GOTOOLCHAIN = 'local'
go vet ./...
go vet -tags dev ./cmd/studio ./internal/studio/... ./internal/workbench
go run github.com/vivaui/viva/tools/appaudit ./cmd/... ./internal/...
go test ./... -count=1 -timeout 5m
go test -tags dev ./cmd/motty ./internal/datadir -count=1 -timeout 180s
$env:STUDIO_TEST_DLV = (Get-Command dlv -CommandType Application).Source
$env:STUDIO_TEST_GOPLS = (Get-Command gopls -CommandType Application).Source
go test -tags dev ./cmd/studio ./internal/studio/... ./tools/studiobench -count=1 -timeout 4m
go test -tags dev ./internal/studio/workbench -run '^TestDelveWorkspace$' -count=10 -timeout 240s -v
```

## 性能记录

### 工程补全

使用 Windows QPC，首次语义诊断后预热一次，在同一未保存选择器上测 100 组。每组分别发一次直接 LSP 请求和一次真实快捷键请求。RPC 包括坐标转换和本地往返；按键到列表包括独立的服务请求、候选转换和 Viva 无头重绘。两组不是同一请求，不能用分位数相减计算 UI 成本。首个诊断含服务启动和项目加载，不等于完整索引耗时。

| 工程 | 首个诊断 | RPC P50 / P95 | 按键到列表 P50 / P95 | 列表最慢 |
| --- | ---: | ---: | ---: | ---: |
| `sum` | 1.04 s | 1.08 / 2.63 ms | 1.46 / 4.21 ms | 9.01 ms |
| Motty | 15.38 s | 34.56 / 129.02 ms | 34.33 / 156.67 ms | 204.02 ms |

预热后两组均满足 300 ms 的目标。Motty 从第二次启动调试到断点、栈帧及作用域可用为 99.68 s（复用 Go 构建缓存，单次，含构建、启动和打开文件）。首次分析等待仍明显，M1 应显示加载进度，不用热补全数据代表冷启动。

### 大文件

ST-006 时 10 MiB 样例会被 4 MiB 限制拒绝。先用隔离构建覆盖层验证首屏 P95 495.7 ms，再在正式路径增加大文件保护并重测。磁盘文件上限 12 MiB，给目标文件的编辑留出空间；超过 4 MiB 时最多 20 万行、单行 1 MiB。保存前对编码后字节执行同样检查。缓冲区超过 4 MiB 时暂停语言同步、显示提示，缩小后重发。高亮与本地语法检查仍限制为 128 KiB。

采用 [ST-006 的生成器和口径](motty-studio-st-006-benchmark.zh-CN.md)，每组 100 次、热文件缓存、无语言工具；下表为正式路径，不含临时覆盖层。单位为毫秒。

| 样例 | 打开 P50 / P95 | 打开最慢 | 滚动 P50 / P95 | 输入 P50 / P95 | 撤销 P50 / P95 |
| --- | ---: | ---: | ---: | ---: | ---: |
| 100 KiB | 10.96 / 15.64 | 17.17 | 0.260 / 0.502 | 2.471 / 4.731 | 2.338 / 4.806 |
| 3.81 MiB · 10 万行 | 127.9 / 199.8 | 219.9 | 0.298 / 0.530 | 3.914 / 5.441 | 2.823 / 3.981 |
| 1 MiB 单行 | 44.93 / 118.8 | 201.1 | 0.323 / 0.478 | 33.52 / 43.06 | 31.92 / 41.41 |
| 10 MiB · 10 万行 | 485.3 / 669.9 | 1375 | 0.298 / 0.923 | 8.870 / 12.52 | 6.705 / 9.227 |

| 样例 | 打开累计分配 B/op | 输入加撤销 B/op | 采样堆峰值增量 B | GC 后保留增量 B |
| --- | ---: | ---: | ---: | ---: |
| 100 KiB | 2,205,388 | 806,438 | 1,855,104 | 845,880 |
| 3.81 MiB · 10 万行 | 68,004,796 | 8,012,429 | 40,489,216 | 18,851,416 |
| 1 MiB 单行 | 9,634,849 | 2,105,997 | 7,214,504 | 3,135,136 |
| 10 MiB · 10 万行 | 126,038,653 | 20,980,364 | 71,925,656 | 37,631,504 |

四组滚动均为 152 B/op、12 次分配，未出现耗时大于 33 ms 的滚动操作。3.81 MiB 样例粘贴 100 KiB 的 P50/P95 为 11.42/15.83 ms。1 MiB 超长行仍有 53 次输入、44 次撤销超过 33 ms；10 MiB 首屏 100 次都超过 33 ms。这些是端到端操作计时，不是 GPU 长帧数。堆峰值按 2 ms 采样，为 Go 对象堆下界，不是进程 RSS；没有采集 gopls 和 Delve 的独立峰值。首屏、滚动和输入 P95 达到 M0 无头目标，但每次大文档编辑的全量快照分配仍是明显成本。

为区分操作延迟和绘制耗时，另开 `VIVA_TRACE=1`，用 `tools/studiobench trace` 按 `scroll` 和 `text` 分组。10 MiB 样例滚动 101 帧（含预热），CPU 侧 `paint + publish` P95 4.815 ms、最大 17.836 ms；输入及撤销 202 帧，P95 8.902 ms、最大 22.985 ms。两组超过 33 ms 的帧均为 0。无头模式不测 `present`。复现时按 ST-006 命令将样例选择器改为 `^10MiBTarget$`，交互项分别为 `^Scroll$` 和 `^InputUndo$`。

## M1 与 M2 建议

- 保留 Viva、文档版本模型及 LSP/DAP 会话。先做项目树、有限数量标签和文档身份管理，限定活动文档的后台分析预算；单独验证分段首次排版、超长行可见区布局以及编辑后的快照复用，不同时重写 UI 和协议层。
- 按[原计划的累计口径](motty-studio-development-plan.zh-CN.md#milestones)，M1 暂按累计 **4～6 人月**、2 人投入估算，M2 暂按累计 **9～12 人月**、2～3 人投入。范围已含前序工作，不相加。取原区间偏上部分是为原生复验、多文档冲突和进程恢复预留时间，不将自动化测试耗时折算为人月。
- M1 首轮应量测空工作区到可操作窗口、原生 IME/DPI/GPU、100 标签三轮关闭后的保留内存。多文件断点需与文档实例绑定；校验和重命名之间仍有竞态窗口，不能宣称保存是跨进程原子比较交换。未测 Linux、macOS、Web 打包及远程调试。
- Java 适配前先固定 JDT LS 与 Java Debug Server 兼容版本，分别配置服务运行 JDK 和项目 JDK，确认授权、离线依赖与缓存隔离。以 Maven 多模块导入、JUnit 启动、源码映射和释放调试子进程作为入口条件，不把已安装 Java 8 当成验收证据。
