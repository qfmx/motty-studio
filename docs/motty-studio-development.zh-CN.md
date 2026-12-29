# Motty Studio 开发启动与工作台

Studio 和 Motty 共用此 Go 模块及同级 `../viva` 源码，但使用独立的桌面应用入口。从仓库根目录在两个终端分别运行：

```powershell
# Motty Studio Dev
go run -tags dev ./cmd/studio
```

```powershell
# Motty Dev（现有入口）
go run -tags dev ./cmd/motty
```

Studio 启动后打开独立的原生工作台；关闭窗口会结束 Studio 进程，不会关闭 Motty。不带 `-tags dev` 时窗口标题是 `Motty Studio`，使用另一套目录。

## Windows 路径

| 用途 | Studio 开发版 | Studio 默认构建 |
| --- | --- | --- |
| 配置根目录 | `%APPDATA%\motty-studio-dev` | `%APPDATA%\motty-studio` |
| 应用日志 | `%APPDATA%\motty-studio-dev\logs\studio.log` | `%APPDATA%\motty-studio\logs\studio.log` |
| 布局偏好 | `%APPDATA%\motty-studio-dev\layout.json` | `%APPDATA%\motty-studio\layout.json` |
| 用户和项目偏好 | `%APPDATA%\motty-studio-dev\settings.json` | `%APPDATA%\motty-studio\settings.json` |
| 最近与固定项目 | `%APPDATA%\motty-studio-dev\recent.json` | `%APPDATA%\motty-studio\recent.json` |
| 缓存根目录（预留，尚未创建） | `%LOCALAPPDATA%\motty-studio-dev` | `%LOCALAPPDATA%\motty-studio` |

其他桌面平台通过 Go 的 `os.UserConfigDir()` 和 `os.UserCacheDir()` 解析基目录，使用相同的 Studio 子目录名。Studio 忽略 `MOTTY_DATA_DIR`，不读写 Motty 的配置数据库，也不接入 Motty 的凭据、自动更新或托盘服务。

## ST-002 实机验收

Windows 11 x64，Go `1.27.5`，Viva `cd9aa3176439f87c40c750761fbe82dedf08c5d6`。使用临时的 `APPDATA` 和 `LOCALAPPDATA`，并向两个进程传入同一个指向临时 Motty 配置的 `MOTTY_DATA_DIR`：

- 同时观察到 `Motty Dev` 和 `Motty Studio Dev` 两个原生进程及窗口。Motty 正常呈现工作台，Studio 正常呈现欢迎页。
- Motty 将 `config.db` 和 `logs\motty.log` 写入 `motty-dev`。Studio 只在 `motty-studio-dev\logs\studio.log` 写入启动日志，未在 `motty-dev` 下写入 Studio 文件。
- 关闭 Studio 窗口后，Studio 日志记录 `exiting normally`、进程以 `0` 退出；Motty 窗口仍在运行。随后用 `go run -tags dev ./cmd/studio` 复验启动、关闭及日志写入，结果一致。
- 两个临时进程均已退出。截图和日志保留在本机临时目录 `%TEMP%\motty-st002.z5d0id`，未纳入仓库。

可分别运行以下命令检查两个构建变体的目录隔离和文件写入：

```powershell
go test ./cmd/studio ./internal/studio/...
go test -tags dev ./cmd/studio ./internal/studio/...
```

## ST-003 工作台布局

新版默认采用 **Studio** 深色主题。已经显式设置为 System、Light 或 Dark 的用户保留原有选择。工作台将菜单、项目切换、编辑命令与原生窗口控制放在同一行。默认窗口为 1250×780（逻辑像素），最小 680×440。界面及回归记录见 [ST-028](motty-studio-st-028-review.zh-CN.md)。

- 点击标题栏的项目名，可以打开文件夹、管理最近项目，或选择最近访问的目录。切换仍走未保存确认和受限打开流程。窗口变窄时，次级菜单和工具按钮按可用宽度隐藏。**File**、设置齿轮和搜索命令始终可用。
- 左侧图标栏上方是项目树、项目搜索、最近项目；下方直接切换 Debug、Run、Terminal、Problems 和 Git。项目树与标签使用相同的文件类型图标。空白草稿中央显示当前快捷键，输入后自动消失。
- 右侧 **Structure** 列出当前 Go 文档的函数、方法、类型、变量和常量；点击条目跳转到对应行。使用本地 Go 解析器读取缓冲区，不要求启动 gopls；正文超过 1 MiB 时暂停。**Go tools** 显示工具版本和来源，受限项目不会执行工具。宽度小于 1150 时暂时隐藏右侧检查器，不改动已保存的面板偏好。
- 底部可切换 Run、Debug、Terminal、Problems、Build、Git 和 Services。运行、构建和 Git 入口目前提供终端引导，独立任务管理和 Git 状态仍在后续计划中。状态栏显示项目、文件、行列、默认换行、编码及缩进。

- 拖动竖向和横向分隔条可分别调节项目面板宽度、工具窗口高度。也可用 Tab 聚焦分隔条，再按方向键调节。缩小窗口时为编辑区和工具窗口保留最小空间。
- `Ctrl+1`、`Ctrl+2`、`Ctrl+3` 分别聚焦项目面板、编辑区、工具窗口；目标面板若已收起，会先展开。`Ctrl+B`、`Ctrl+J` 分别开合项目面板和工具窗口，也可点左上文件夹和右下工具窗口图标。macOS 用 `Cmd` 代替 `Ctrl`。焦点在底部标签时，左右方向键切换标签，不调整分隔条。
- 正常关闭 Studio 时保存变更后的分隔比例、面板开合与选中标签。窗口临时缩小不会覆盖首选分隔比例。损坏或版本不兼容的布局文件会记录到日志并保留原样，本次使用默认布局。

**验收记录**：在 Windows 11 x64 原生窗口确认了三段布局、焦点反馈和项目面板开合；关闭后重新启动，确认项目面板的隐藏状态、Build 标签和分隔比例恢复。原生鼠标拖动未通过桌面自动化执行；两个方向的拖动、最小尺寸约束及面板内键盘路由通过 Viva 无头交互测试。Studio 默认与 `dev` 构建测试、Motty 启动相关回归、`go vet` 和 Viva 窗口审计均通过。截图及日志保存于本机临时目录 `%TEMP%\motty-st003.FrBspD`。

## ST-004 Go 暂存编辑器

运行 `go run -tags dev ./cmd/studio` 后，中央编辑区直接打开内存中的 `scratch.go`。它包含一段可编辑的 Go 示例。`Ctrl+2`（macOS 为 `Cmd+2`）将焦点放到文本控件。可以用鼠标拖选或 `Shift` 加方向键选择文本；`Ctrl+Z` / `Ctrl+Shift+Z`（macOS 使用 `Cmd`）或标题栏的 Undo / Redo 按钮可撤销和重做。

编辑器使用 Viva 的同一个文本缓冲区处理文字、选区、组合输入和撤销历史，支持行号、当前行、匹配括号、Go 词法着色及缩进。词法着色仅用于小缓冲区（上限 128 KiB），不影响更长文本的编辑。未显式保存的暂存区重启后会恢复到内置示例；ST-005 已支持将其另存为文件。

**验收记录**：在 Windows 11 原生窗口确认了 Go 高亮，通过 Windows UI Automation 插入 `中文输入验证🙂` 并回读，Undo / Redo 按钮分别移除和恢复文字。Viva 无头编辑驱动另行验证了预编辑到提交、中文与 emoji 的鼠标和键盘选区、一次撤销恢复原文本和选区，以及焦点切换不丢内容。未操作 Windows 拼音候选窗，原生系统输入法端到端仍待人工复验。Studio 默认与 `dev` 构建测试、Motty 启动回归、`go vet` 和 Viva 窗口审计通过。验收截图保存在本机临时目录 `%TEMP%\motty-st004.GTZ6CL`。

## ST-005 打开和保存文档

Studio 一次显示一个编辑区，可在[打开的文档列表](#st-017)中切换。用工具栏 **New / Open / Save / Save As**，或使用 `Ctrl+N`、`Ctrl+O`、`Ctrl+S`、`Ctrl+Shift+S`（macOS 用 `Cmd` 代替 `Ctrl`）。也可以从仓库根目录直接打开指定文件：

```powershell
go run -tags dev ./cmd/studio "C:\path with spaces\main.go"
```

- 支持最大 12 MiB 的 UTF-8 普通文本文件。超过 4 MiB 的文件最多 20 万行、单行最多 1 MiB，打开和保存使用相同的磁盘字节限制。Go 缓冲区的 UTF-8 / LF 正文超过 4 MiB 时显示 **Large file · syntax and LSP paused**，暂停向语言服务同步该文档，缩小后重新同步；本地词法着色和语法检查仍以 128 KiB 为限。保存保留 BOM 和已有行的 LF、CRLF 或 CR，包括混合换行；新行用原文件中最常见的换行（并列优先 LF，再 CRLF、CR）。新建和暂存文档默认无 BOM、使用 LF。不支持的编码、二进制文件或超限文件会报错，不会替换当前编辑器内容。
- 文件名后的 `*` 表示有未保存修改。新建和打开其他文件会保留当前草稿。关闭、重新加载或退出时，可以保存后继续、放弃修改或取消。**Save As** 只创建新目标，不覆盖已有文件，即使另一进程在位置选定后创建了它。
- 保存已有文件前会校验磁盘文件的身份、元数据和字节，并在提交同目录暂存文件前再次核对。检测到文件变化、被移走或被替换时，保存会被拦截，并提供 **Keep Editing / Compare / Reload / Save Copy**。比较是只读观察，最多比较合计 512 KiB 的文本。文件系统的校验和重命名是两个操作，不提供与其他写入者之间的原子 compare-and-swap；当前也不主动监听文件变化。

**验收记录**：在 Windows 11 原生 Studio 用命令行打开临时 Go 文件，通过界面编辑、保存并重启回读；磁盘字节验证了 UTF-8 BOM 和混合换行。另一次实测在保存前从外部修改文件，原生窗口显示冲突和两侧只读对比，磁盘内容未被覆盖；确认放弃内存编辑后成功重新加载了磁盘版本。原生选择器从界面打开后未完成端到端文件选择；Open 和 Save As 的后续流程、保存副本和未保存退出确认由 Viva 无头交互测试覆盖。截图保留在本机临时目录 `%TEMP%\motty-st005.PEbGtx`。

## ST-006 大文件基准

[ST-006 实测基线](motty-studio-st-006-benchmark.zh-CN.md)包括 10 万行、100 KiB、无换行超长单行及大段粘贴。当时超限的 10 MiB / 10 万行样例已在 [ST-014 复测](motty-studio-st-014-review.zh-CN.md)。

## ST-007 断点栏和执行行

- 单击编辑器行号左侧的断点栏可添加或移除断点；编辑区聚焦时也可按 `Ctrl+F8`（macOS 为 `Cmd+F8`）切换光标所在行的断点。断点按源码行而非屏幕行记录。新断点以浅红圆点显示，等待调试器验证；编辑器也支持显示已验证（红色）和无法绑定（灰色）的状态。绑定状态由 [ST-012 的 Delve 会话](#st-012-接入-delve)提供。
- 点击行号右侧的折叠箭头可开合 Go 的多行花括号块；标题栏的 **− / +** 调节编辑器字号。折叠隐藏的断点不会移动到折叠标题行，展开后仍在原源码行。Go 折叠沿用词法扫描的 128 KiB 上限；超过上限仍可滚动、缩放并设置断点。
- 未配置 Delve 时，把光标放到目标行，在底部 **Debug → Preview execution line** 可预览黄色执行标记；**Clear preview** 清除。执行位置接口会展开覆盖目标的折叠块并滚动到目标行；清除前不会折叠隐藏该行。该预览不运行程序。
- [DBG-01](motty-studio-advanced-debugging-plan.zh-CN.md#dbg-01-多文件断点统一管理) 统一管理多文件断点。[DBG-02](motty-studio-advanced-debugging-plan.zh-CN.md#dbg-02-断点持久化) 在关闭项目或退出 Studio 时保存定义，按原工作区范围重新打开后自动恢复，需显式启动调试才能验证。未命名、未选择工作区或范围外的文件仅保留内存标记。普通编辑和撤销会跟踪仍存在的断点行；删除一行会移除该行的断点。提交源码改动后，执行标记清除、存留断点退回待验证。单独增删标记不会把文档标为已修改。

**验收记录**：Viva 无头交互测试覆盖滚轮滚动、嵌套折叠、字号调整后按行号切换断点，执行行展开并滚入可见区，以及两种标记在同一行共存。另验证了文件切换、编辑和撤销、取消 IME 预编辑、文末空白区域不误设断点。十万行样例复跑 100 次滚动，P95 为 0.063 ms，152 B/op、12 allocs/op；该数字为本机无头采样，不是原生呈现耗时。未复测 Windows 多显示器 DPI 切换。

## ST-008 补全浮窗和诊断标记

- **补全**：在 Go 编辑器里按 `Ctrl+Space`；如果系统输入法占用了这个快捷键，可用 `Alt+/`（macOS 为 `Option+/`）。例如在 `scratch.go` 中把光标放在 `greet` 调用处，输入 `gre` 后触发补全。可继续键入缩小候选范围，按 `↑` / `↓` 选择，按 `Enter` / `Tab` 或单击候选提交，按 `Esc` 关闭。一次提交是一次撤销操作，不抢走编辑区焦点。
- **位置与输入法**：候选浮窗对齐光标，靠近编辑区下边缘时可翻到上方；光标滚出视口时隐藏，滚回后恢复。切换面板、窗口失焦或进入中文预编辑时关闭，不接管输入法候选。诊断也不把已提交内容的偏移画到预编辑文本上；取消预编辑并恢复原文时，原标记会恢复。
- **诊断**：选择底部 **Problems → Check Go syntax** 检查当前缓冲区（含未保存内容）。错误、警告和信息可分别显示为独立的下划线或点标记，末尾缺少 `}` 一类问题也可标在文末。点击问题行可展开相关折叠、定位源码并把焦点交回编辑器。源码变更后旧标记清除；可再次运行检查。
- **范围**：本地补全只使用 Go 关键字、预声明标识符和当前文件中的标识符；本地检查只检查 Go 语法。两者上限均为 128 KiB，不启动 LSP，也不提供语义补全、自动导包或快速修复。编辑器按文档实例和修订校验服务结果，拒绝过期结果和落在 UTF-8 字符内部的范围；LSP 传输与 gopls 接入分别留给 ST-009 / ST-010。

**验收记录**：Viva 无头交互测试覆盖中文预编辑、Unicode 补全及一次撤销、滚动锚点、浮窗边界和焦点切换、诊断与断点及执行标记共存、折叠跳转和修改后清除旧诊断。100 KiB 和十万行样例各复跑 100 次滚动，无浮窗时仍为 152 B/op、12 allocs/op。未进行原生 Windows 拼音候选窗的端到端实测。

## ST-009 LSP 传输和文档同步

Studio 默认不启动语言工具。协议联调时，可显式指定**可信**的本地 stdio 服务和工作区，参数直接传给子进程，不经过 shell。以下路径需替换为本机实际路径，`-lsp-arg` 可重复传入：

```powershell
go run -tags dev ./cmd/studio -lsp-command "C:\tools\lsp-server.exe" -lsp-root "C:\src\demo" "C:\src\demo\main.go"
```

- 打开工作区内有文件路径的 Go 文档才懒启动服务；暂存区和未保存到磁盘的新文档不启动。**Services** 面板显示会话状态和重启次数。服务停止读取或异常退出不会阻塞普通编辑；连续失败最多自动重启两次，恢复时优先发送活动和有未保存修改的文档，再恢复其余打开的文档。
- 初始化协商 UTF-8 或 UTF-16（默认 UTF-16）和同步能力。按能力发送 `didOpen`、全量或增量 `didChange`、`didSave`、`didClose`。同步的是编辑器的 UTF-8 / LF 文本，不改变文件保存时的 BOM 和换行格式。中文预编辑不发送，提交、粘贴、撤销和重做才产生已提交快照。同一 URI 待发送的连续编辑可合并，不跨越保存、关闭和重开边界。
- 请求关联文档实例、修订和连接代次；源文件变化会取消在途请求。带版本的诊断必须与当前线上的版本一致。未带版本的诊断只能按当前连接和已同步 URI 判断归属，协议无法判断服务器是否用旧文本生成。源码内容和子进程 stderr 不写入 Studio 日志；未声明的服务端请求不会触发本地编辑或命令执行。
- 正常退出尝试 `didClose → shutdown → exit`，超时则终止进程并等待回收。实际 gopls 联调见 ST-010，多文档同步与 Problems 导航见 [ST-020](#st-020)。工具不在沙箱中运行，仅对可信工作区启用。

**验收记录**：使用测试二进制启动可控 stdio 假服务，覆盖分段消息、乱序与迟到响应、取消、全量与增量同步、保存屏障、同 URI 重开、崩溃重启后重发未保存文本、重试上限和关闭超时。Studio 无头测试验证打开、中文提交、撤销/重做、保存及切换文档，坐标测试覆盖中文、emoji、组合字符、CRLF 和 Windows 盘符、UNC、空格。复现：

```powershell
go test ./internal/studio/lsp ./internal/studio/workbench -count=1 -timeout 90s
```

## ST-010 接入 gopls

本阶段在 Windows x64 实测 **gopls `v0.25.0`** 与 Go `1.27.5`。Studio 不下载、不捆绑 gopls，也不会因为打开 Go 文件而自动信任项目。用已安装的程序显式启用，例如在仓库根目录运行：

```powershell
$gopls = (Get-Command gopls -CommandType Application).Source
& $gopls version
$root = 'C:\src\demo' # 换成可信、已有 go.mod 的工作区
$source = Join-Path $root 'main.go'
go run -tags dev ./cmd/studio -gopls "$gopls" -lsp-root "$root" "$source"
```

- **语义补全**：`Ctrl+Space` 或 `Alt+/`。gopls 使用当前缓冲区，不要求先保存。同一候选带来的源码替换和附加文本编辑（例如导包）可一次撤销；暂不执行候选中的命令或 snippet。服务不可用时仍可使用本地词法补全。
- **跳转定义**：把光标放在标识符内按 `F12`。支持未保存缓冲区中的定义和可信工作区内的跨包跳转。跨文件跳转保留原文档及其未保存修改。默认不打开工作区外的标准库或依赖路径；ST-014 可用 `-lsp-source` 额外授权依赖源码目录的定义跳转。
- **实时诊断**：gopls 推送的诊断出现在编辑器标记和 **Problems** 列表中；点击问题可定位。变更后旧标记失效，服务器返回新批次（包括空列表）时更新。手动 **Check Go syntax** 的结果和 gopls 批次分开管理。
- 启动方式只用于可信工作区。`-gopls` 不自动下载依赖或 Go 工具链；缺失的依赖需事先准备。工具进程不在沙箱中。未指定 gopls 时，原有本地补全、语法检查和通用 `-lsp-command` 联调方式仍可用。

**验收记录**：真实 gopls 子进程与 Viva 无头工作台联测了无外部依赖的小型 Go 模块。未保存的选择器可补全；修复未定义名称后收到空诊断批次；`F12` 可定位只在未保存缓冲区中出现的声明，也可跨包跳转并保留来源草稿。假服务还验证了失焦取消后迟到的候选不会重开浮窗。未在真实 Windows 桌面用拼音候选窗复测。

```powershell
$env:STUDIO_TEST_GOPLS = (Get-Command gopls -CommandType Application).Source
go test ./internal/studio/workbench -run '^TestGoplsWorkspace$' -count=1 -timeout 95s
```

## ST-011 DAP 会话和事件处理

`internal/studio/dap` 是独立的会话核心，不自动启动调试工具。ST-011 用假适配器覆盖协议时序，ST-012 接入真实 Delve 和编辑器标记，[ST-013](#st-013-栈帧作用域和变量) 接入 goroutine、栈帧、作用域和变量树。

- 会话通过有界的 `Content-Length` 标准流收发 DAP JSON。`initialize` 成功后发送 `launch` / `attach`，收到 `initialized` 才逐文件发送完整断点集合；适配器支持时发送 `configurationDone`，不提前等待最终的 `launch` / `attach` 响应。
- 断点快照区分请求行、实际绑定行和验证结果。处理 `stopped`、`continued`、`output`、`breakpoint`、`exited` 和 `terminated` 事件，保留有界的控制台尾部。继续和单步命令与当前暂停序号绑定；继续或再次暂停后，旧栈帧/变量查询失效，迟到结果不会覆盖新状态。
- 用户停止时发送 `disconnect`。启动模式和附加模式遵循各自终止语义，不请求停止附加的外部目标。启动模式断开超时会关闭传输并回收本次启动的本地适配器；附加模式超时保留连接等待确认或重试；不接受适配器反向发来的终端或命令执行请求。协议和进程 IO 都不依赖 Viva 窗口线程。

**验收记录**：可控假适配器覆盖拆分消息、先 `initialized` 后最终 `launch` 回包、断点实际行移动、暂停/继续/单步其中的事件与响应乱序、失效查询、退出码、附加模式断开、启动超时和异常断线。另用本地 stdio 假适配器验证：忽略 `disconnect` 时会被强制关闭并等待回收。真实 Delve 的复现步骤见下节。协议测试：

```powershell
go test ./internal/studio/dap ./internal/studio/stdioframe ./internal/studio/lsp -count=1 -timeout 60s
```

## ST-012 接入 Delve

在 Windows x64、Go `1.27.5`、Delve `1.28.0` 上验证。Studio 不安装或捆绑 Delve。请从仓库根目录运行，使用已安装的可信 `dlv` 和[固定 Go 模块](../internal/studio/delve/testdata/sum/main.go)：

```powershell
$dlv = (Get-Command dlv -CommandType Application).Source
& $dlv version
$pkg = (Resolve-Path '.\internal\studio\delve\testdata\sum').Path
go run -tags dev ./cmd/studio -dlv "$dlv" -debug-dir "$pkg" "$pkg\main.go"
```

1. 在第 6 行 `result := a + b` 左侧单击断点栏，或将光标放在该行按 `Ctrl+F8`。选择底部 **Debug → Start Debugging**（`Shift+F9`）。断点由浅红变红表示已验证，灰色表示无法绑定；黄色执行行来自暂停线程的实际栈顶。
2. **Step Over**（`F8`）停到第 7 行。移除第 6 行的断点，在第 12 行 `fmt.Println(answer)` 增加断点，按 **Continue**（`F9`）运行到该行。再继续，输出 `5`，退出码为 `0`。
3. 把断点改到第 11 行 `answer := sum(2, 3)`，再次启动。**Step Into**（`F7`）进入 `sum`，**Step Out**（`Shift+F8`）回到 `main`。用 **Stop**（`Ctrl+F2`）结束会话，执行行清除，断点回到待验证。运行中也可用 **Pause** 暂停。macOS 用 `Cmd` 代替 `Ctrl`。

### 启动与边界

- `-dlv` 和 `-debug-dir` 需同时指定绝对路径。启动调试会编译并执行该目录的整个 Go `main` 包，不只执行编辑器里的文件。工具不在沙箱中，仅对可信代码使用。默认不启用调试；配置后也要显式启动。可同时传入 ST-010 的 `-gopls` 和 `-lsp-root`。
- 默认仅调试启动包目录内已保存的非测试 `.go` 源文件；跨包断点需显式指定 `-debug-root`。启动前复核打开时或上次保存时的磁盘版本，不自动保存，也不持续监听外部修改。断点按来源文件全量替换。切换同一调试范围内版本一致的 Go 文件或收起面板可保持会话；切换到范围外或版本异常的文件时先确认是否停止，提交源码修改或另存到新路径仍会停止调试。选中帧位于其他文件时，点击 **Open Source** 可打开授权范围内的源码，不自动打开适配器提供的文件。
- Studio 只在 `127.0.0.1` 上短暂监听系统分配的端口，让 `dlv dap --client-addr` 回连一次。调试二进制放入独立临时目录，构建关闭自动依赖和工具链下载。停止或退出时先尝试 DAP `disconnect`，超时清理本次启动的工具进程树。Debug 面板显示有界的输出尾部，不向 Studio 日志写入程序输出。

**验收记录**：真实 Delve 与 Viva 无头工作台在含中文和空格的临时路径上完成上述两轮操作，连续重复 10 次（20 个会话）均通过，结束后未观察到残留 `dlv` 或调试样例进程。另测启动中关闭、运行中暂停、暂停时编辑、运行中关闭和临时输出清理。未做原生桌面人工验收。暂停时的栈帧与变量查看见下节。

```powershell
$env:STUDIO_TEST_DLV = (Get-Command dlv -CommandType Application).Source
go test ./internal/studio/workbench -run '^TestDelve(Workspace|Lifecycle)$' -count=1 -timeout 180s
go test ./internal/studio/workbench -run '^TestDelveWorkspace$' -count=10 -timeout 240s
```

## ST-013 栈帧、作用域和变量

沿用 [ST-012 的启动命令和固定样例](#st-012-接入-delve)。在 `main.go` 第 6 行打断点，按 `Shift+F9` 启动。暂停后 **Debug** 面板同时显示 goroutine 与调用栈、作用域与变量树、控制台。拖动工具窗口上边缘可以查看更多行。

1. 左侧下拉框选择 goroutine。Delve 将 Go 的 goroutine 作为 DAP 线程提供，单步使用选中的 goroutine。默认选中暂停线程和栈顶。第 6 行暂停时，`main.sum` 的 **Locals** 中可见 `a: int = 2` 和 `b: int = 3`。Delve 将参数和局部变量放在同一作用域。
2. 点击 `main.main` 栈帧，执行行定位到调用点（第 11 行），变量改为调用方的内容。点击 `main.sum` 回到第 6 行。切换栈帧只改变查看位置，不执行程序。其他文件的栈帧可查看变量和来源位置，但不会替换当前文档或在当前文件误标执行行。
3. 按 `F8` 到第 7 行，查看 `result: int = 5`。按 `Shift+F8` 单步跳出；若仍在赋值行，按一次 `F8` 完成赋值。第 12 行 `main.main` 的 **Locals** 显示 `answer: int = 5`。按 `F9` 继续，变量树与执行标记清除，程序输出 `5` 并正常退出。

默认展开第一个非高开销作用域。点击箭头展开或收起结构体、切片等子项；按适配器返回的数量和分页能力显示 **More variables** 或 **More frames**。单页请求最多 32 个索引项，未给出数量的作用域按整组读取并限制显示条数。每次暂停最多列出 512 个线程条目（另保留被截断的暂停线程）、每个线程最多 256 帧、每帧最多 32 个作用域和 512 个变量节点，变量树深度最多 12 层。修改变量、表达式求值和 Watch 见下节。

切换线程或栈帧会取消旧选择的查询。继续、单步、停止和断线会丢弃旧暂停的栈帧和变量引用；即使下一次暂停复用了相同的数字 ID，旧结果也不能回填。查询和解析在后台执行，不把变量内容写入 Studio 日志。

**验收记录**：Windows x64、Go `1.27.5`、Delve `1.28.0` 与 Viva 无头工作台联测，核验了样例参数、切换调用方与被调用方、局部计算结果、调用方接收的返回值、继续后清理及退出码。另用结构体中的 35 项切片验证按需展开和翻页，第二页读到 `[34] = 42`。可控适配器测试覆盖缺少暂停线程 ID、切换 goroutine、旧栈帧的迟到变量、继续后的迟到作用域以及分页请求。未做原生桌面人工验收。

```powershell
go test ./internal/studio/dap ./internal/studio/workbench -run 'Inspection' -count=1 -timeout 60s
$env:STUDIO_TEST_DLV = (Get-Command dlv -CommandType Application).Source
go test ./internal/studio/workbench -run '^TestDelve(Inspection|VariableTree)$' -count=1 -timeout 180s
```

## DBG-03～08 高级调试

2026-12-29，Windows 11 x64、Go 1.27.5、Delve 1.28.0、Viva 无头工作台。按 [ST-012](#st-012-接入-delve) 配置可信包及工具。完整发布条件见[专项方案](motty-studio-advanced-debugging-plan.zh-CN.md#7-验收与发布条件)。

- **DBG-03**：右键断点栏，或在 **Debug → Breakpoints → Edit** 中选择 **Pause** 或 **Log**。可选条件 `a == 2`，日志模板 `sum({a}, {b}) = {a+b}`。**Apply Line** 一次提交整项，取消不创建标记。条件和模板随断点明文保存，不应包含秘密。适配器不支持所需能力时跳过整项并显示原因。双文件样例中，`sum(1,3)`、`sum(2,3)` 仅第二次命中条件断点；无条件日志输出两次，加条件只输出第二次，均未进入可见暂停。
- **DBG-04、05**：暂停并选择帧后进入 **Evaluate Expression**，可带入选中文本，输入 `a+b` 后点 **Evaluate**。可展开、复制值或 **Add to Watch**。**Watch** 支持增删、修改、启停和手动刷新。最多 32 条，同时 2 项，每项超时 2 秒。表达式跨会话保留到关闭工作区，不写盘。支持字段、索引、算术、比较、`len`、`cap`；不支持赋值、调用其他函数或 Delve 命令。固定样例中求值和监视均得 `5`，切到调用帧显示作用域错误，切回恢复。假适配器覆盖编辑、删除期间迟到的 Watch 回包。
- **DBG-06**：在 **Variables → Set Value** 核对名称、类型和旧值，输入匹配类型的标量字面量，点 **Apply Value**。写入时不能切帧、继续、单步或再次写入，仍可停止。成功后重新读作用域和表达式；超时或断线不自动重试，结果未知时需结束会话。字符串、只读项、截断名称和没有可靠父引用的节点不提供修改入口。

**DBG-06 尚未满足固定样例的输出标准。** 原始 `sum` 第 6 行把 `a` 改为 `7` 后，重新加载得到 `a=7`，求值和 Watch 都得到 `10`。但 Go 1.27.5 的 amd64 `-N -l` 构建在该行执行 `ADDQ BX, AX`，寄存器仍保留旧参数，单步后 `result=5`，程序输出 `5`。Delve 确认写入并不保证影响已经复制的值。对照样例通过 `read(&a) + read(&b)` 从内存重新读取，单步和程序输出均为 `10`。另测可寻址结构体的 bool、float64、int 字段逐次重读，输出 `&{true 2.5 7 safe}`。客户端不代写寄存器，不伪造目标输出。

**DBG-07 默认禁用。** **Attach to Process…** 及 `Config.Attach` 均受安全检查限制，不提供用户开关。Windows 进程选择逻辑只读取同用户本机 Go 进程的路径、PID 和创建时间，不读取命令行和环境。真实测试仅使用测试自己构建并启动的[心跳程序](../internal/studio/delve/testdata/heartbeat/main.go)。暂停、运行各分离 10 次，PID、创建时间不变，心跳恢复，Delve 退出。另测附加中取消、断点、栈帧和 Watch `tick`。假适配器验证分离超时保留连接供重试，不请求终止目标。

**阻塞原因**：Delve 1.28.0 使用 Windows `DebugActiveProcess`，本次检查未发现其关闭调试器退出时终止目标的默认行为。Studio 的工具 Job 使用 `KILL_ON_JOB_CLOSE`。模拟适配器异常结束后，心跳丢失，不能保证外部进程安全。`TestDelveDetachSafety/crash` 输出 `UNSAFE` 时，测试通过仅表示入口仍被禁用。需更换或修复调试器并复测崩溃、拒绝访问、目标退出、分离超时、窗口关闭等路径后再考虑开放。

**DBG-08**：执行 Studio 默认及 `dev` 测试、`go vet`、真实 Delve 测试和 `TestDelveWorkspace` 十轮（20 个启动会话）。Viva 无头覆盖右键断点、中文模板、取消、焦点、快捷键、切帧和面板切换。原生桌面自动化服务超时，Windows 右键、系统输入法、缩放及关闭流程尚待原生验收。上述两项发布阻塞不因自动化用例通过而解除。

```powershell
go test ./cmd/studio ./internal/studio/... -count=1
go test -tags dev ./cmd/studio ./internal/studio/... -count=1
go vet -tags dev ./cmd/studio ./internal/studio/...
$env:STUDIO_TEST_DLV = (Get-Command dlv -CommandType Application).Source
go test -tags dev ./internal/studio/delve ./internal/studio/workbench -run '^TestDelve' -count=1 -timeout 10m -v
go test -tags dev ./internal/studio/workbench -run '^TestDelveWorkspace$' -count=10 -timeout 10m -v
```

## ST-014 真实项目集成、故障恢复和评审

[Windows 演示、实测指标、失败记录及 M0 决策](motty-studio-st-014-review.zh-CN.md)覆盖 `sum` 与隔离副本中的 Motty Dev。以下参数都不自动启动调试器：

- `-lsp-source` 额外授权一个绝对目录供 `F12` 打开 Go 定义，可重复，需配合 `-gopls`。例如 `-lsp-root C:\src\motty -lsp-source C:\src\viva`。此设置不增加 gopls 工作区，Studio 不向它同步该目录中工作区外的编辑器草稿；gopls 仍可根据 `go.mod` 在磁盘上加载依赖。

- `-debug-root` 指定允许设置跨包断点的可信源码目录，必须包含 `-debug-dir`。实际编译和启动的仍是 `-debug-dir` 中的整个 `main` 包。它与 `-lsp-root` 独立授权，不要把用户目录作为工作区。
- `-go-tags dev` 或 `-go-tags dev,vivahead` 让 gopls 和 Delve 使用相同的 Go 构建标签。只接受逗号分隔的标签名，不接收任意编译选项。`vivahead` 供自动化使用；桌面演示用 `dev`。

从仓库根目录在 PowerShell 中执行以下命令可自动复制两个本地 Git 索引，在临时目录中验证补全、跳转、构建取消、重新启动、打开本地文件并命中 `paintCodeEditor`。需要相邻的 `../viva`，以及本机已准备好的 Go 依赖、gopls 和 Delve。此命令只用于可信副本。

```powershell
$env:STUDIO_TEST_GOPLS = (Get-Command gopls -CommandType Application).Source
$env:STUDIO_TEST_DLV = (Get-Command dlv -CommandType Application).Source
$env:STUDIO_TEST_MOTTY = '1'
go test -tags dev ./internal/studio/workbench -run '^TestST014(Small|Motty)Workspace$' -count=1 -timeout 14m -v
```

<a id="st-015"></a>

## ST-015 单根项目会话

从 Motty 仓库根目录运行 `go run -tags dev ./cmd/studio`，在左侧 **Project → Open Folder** 或 **File → Open Folder…** 选择目录。也可以直接指定文件夹，例如：

```powershell
go run -tags dev ./cmd/studio .
```

- **打开**：后台检查目录是否可列出，显示解析后的根名称和路径，打开空白 `Untitled.go`。`Cancel Check` 取消等待。再次选择同一根不会清空草稿。通过[项目树](#st-018)浏览项目内的普通文件。**Open** 或 `Ctrl+O` 仍可独立选择项目外的文件。
- **权限**：每个新会话默认 `Restricted`。`Trust Folder… → Trust Once` 只对本次会话授权，`Revoke Trust` 撤销授权并保留编辑内容。两种模式都不自动启动 Go、gopls、Delve、Git 或终端，不记住信任。工具发现见 ST-027。
- **切换与关闭**：`Switch Folder` 选择另一目录，`Close Project` 回到 `scratch.go`。存在未保存内容时可取消、放弃或保存后继续。保存失败、目标目录被替换都不切换项目。切换不继承旧会话授权。
- **兼容已有命令行**：显式语言和调试参数继续搭配源文件使用，不与目录参数混用。从已配置工具的窗口打开文件夹时，先提示将停用旧工具；取消会保留原会话，确认并完成保存检查后才等待工具退出。若需重新启用，按 ST-010 / ST-012 的方式启动。

**自动验收**：使用 [Viva 无头工作台](../internal/studio/workbench/project_test.go) 的目录选择模拟、受控后台任务、测试语言服务器和真实 Delve。覆盖取消、同名目录往返、无效目标、脏文档与冲突、确认期间替换目录、旧检查迟到、撤销授权、关闭任务和暂停时切换。[目录测试](../internal/studio/workspace/session_test.go) 另验空目录、内容变化、目录别名和取消。未人工操作 Windows 原生文件夹选择器。复现需本机已安装受支持的 Delve；未设置变量时真实调试用例会跳过。

```powershell
$env:STUDIO_TEST_DLV = (Get-Command dlv -CommandType Application).Source
go test -tags dev ./internal/studio/workspace ./internal/studio/workbench -run '^Test(InspectRoot|InspectFolderAlias|ST015.*)$' -count=1 -timeout 120s -v
```

<a id="st-016"></a>

## ST-016 设置中心与最近打开的项目

### 设置与命令

- **File → Settings…** 或 `Ctrl+Alt+S` 打开设置中心。窗口右上角也有设置齿轮。搜索设置名称或快捷键，调整 **Theme**（Studio / System / Light / Dark）、字号（10～26）、制表符宽度（1～8）、缩进参考线或当前行高亮。**Apply** 立即应用，**Cancel** 或 Esc 放弃草稿。宽窗口顶部撤销和重做右边的 − / + 只调整当前视图的临时缩放。
- 在项目内可切换 **User** 和 **Project**。优先级为项目覆盖 → 用户偏好 → 内置默认。每行标注当前层看到的值来源。**Reset** 清除该项覆盖，**Restore Defaults** 只清除选中层，仍需 Apply。项目偏好仅保存在本机，按解析后的根路径区分，不写入仓库。
- **File → Search Commands…** 或 `Ctrl+Shift+A` 查找并执行工作台命令。快捷键设置接受一个主修饰键、可选 Alt / Shift 和一个字母或数字，如 `Ctrl+Shift+M`，清空可解绑。macOS 上主修饰键为 Cmd。重复绑定、与其他项目覆盖冲突或占用保留编辑键会阻止应用。调试和编辑器专用键位仍由原控件处理，多段键位、工具路径发现不在本轮范围。

### 最近项目

- 未打开项目时，在左侧 **Project** 面板查看 **Pinned** 和 **Recent**。也可从 **Manage Recent**、**File → Recent Projects…** 或 `Ctrl+Alt+O` 管理。成功打开的项目按最近使用顺序去重；固定项独立于 20 条非固定记录。取消切换或打开失败不计入访问。
- 打开记录仍走 ST-015 的目录检查、保存确认与受限模式，不自动恢复信任。启动时不扫描历史目录；尝试打开不可用目录后标为 **Unavailable**。**Locate…** 重新选择并验证位置，只更新记录和固定状态，不迁移项目偏好、不自动打开。**Pin / Unpin** 固定或取消固定；**Remove** 移除单条；**Clear Recent…** 确认后只清除非固定记录。上述操作都不删除项目或磁盘文件。恢复标签和光标位置见 [ST-023](#st-023)。
- `settings.json` 和 `recent.json` 分别校验版本，在后台通过同目录临时文件替换，退出前等待最后一次写入。损坏或不兼容时保留原文件，该部分修改仅本次有效，另一份文件仍可正常使用。若收到写入警告，查看状态栏提示；退出后备份并修复对应文件再重新启动。

**验证**：配置层覆盖、冲突、历史上限与重定位合并、异常文件保留、写入队列退出，以及 Viva 无头窗口的搜索、应用、取消、恢复默认、重启重读、项目切换、失效目录定位和最小窗口操作。原生系统主题切换和目录选择器仍需桌面人工复验。

```powershell
go test -tags dev ./internal/studio/settings -count=1
go test -tags dev ./internal/studio/editor ./internal/studio/workbench -run '^Test(EditorPreferences|ST016)' -count=1 -timeout 90s -v
```

<a id="st-017"></a>

## ST-017 文档表与保存队列

- **打开和切换**：`Ctrl+O` 打开文件，`Ctrl+N` 创建独立草稿。在左侧 **Project → Open Documents** 中切换；若面板隐藏，按 `Ctrl+B`。同名文件显示所在目录，悬停可看完整路径，未命名草稿按编号区分。无需先打开项目。再次打开同一文件会回到原有编辑位置，不会用磁盘内容替换草稿。要重新从磁盘读取，可先关闭再打开。
- **编辑**：各文档保留选区、滚动、折叠和撤销记录。Viva 的文本控件同时管理当前选区和撤销历史，Studio 在切换时暂存视图选区，重新激活时恢复方向和光标。一个文档只有一份正文和撤销历史。输入法预编辑期间请先提交或取消，再切换和保存。
- **保存**：`Ctrl+S` 保存当前文档，**File → Save All** 逐份提交已修改的文档。未命名草稿需要选取新路径。保存期间可继续编辑或切换；同一文档的后续保存合并到最新请求，不同文档可并行写入。`Saving` 表示正在保存，`*` 表示仍有未保存内容。保存失败时悬停查看原因。`Ctrl+Shift+S` 另存到不存在的新文件，成功后才切换路径。
- **关闭**：`Ctrl+W` 关闭当前文档，**File → Close All** 关闭全部并保留空白编辑区。关闭、切换项目和退出都先等待在途写入，再逐项询问。**Discard** 只记录选择，全部保存成功、确认期间没有新编辑后才关闭。取消选择路径或发生冲突时，已保存的文件仍为已保存，其余草稿继续保留。冲突框显示发生冲突的文件路径，即使已切换到另一文档，比较、重载和另存副本也针对该路径。处理完冲突后重新发起关闭。

**范围**：本轮只显示一个编辑区。跨文件使用其他草稿中的未保存声明见 [ST-020](#st-020)。目录树、标签、多文档语言同步、文件监听和双栏分别见 ST-018、019、020、021、023。退出后不会自动恢复草稿。

**验收**：[文档与视图测试](../internal/studio/editor/document_test.go)验证两视图共享一份历史、重建视图和取消组合输入。[Viva 无头工作台测试](../internal/studio/workbench/documents_test.go)验证同名文件、路径别名、乱序读取、暂停第 8 版写入后编辑到第 9 版、切换与撤销、保存失败、取消另存及部分冲突重试；[Windows 联接测试](../internal/studio/workbench/documents_windows_test.go)覆盖目录联接和已经删除但仍在编辑的目标。未做原生桌面人工复验。

```powershell
go test -tags dev ./internal/studio/editor ./internal/studio/workbench -run '^TestST017' -count=1 -v
go test -tags dev ./internal/studio/document -count=1
```

<a id="st-018"></a>

## ST-018 项目目录树

在 **File → Open Folder…** 选择项目。左侧 **Project** 面板自动列出根目录的第一层，目录排在文件前，同类按名称排序。未打开项目时仍显示欢迎页。项目树下方是独立滚动的 **Open Documents**，底部保留授权、切换和关闭项目入口。可将鼠标停在图标上查看操作名称。

- **浏览**：单击目录展开或收起。`Ctrl+1` 将焦点放到树中，`↑`、`↓` 移动，`→` 展开或进入子项，`←` 收起或返回父目录，`Home` / `End` 跳到首尾。单击文件[预览](#st-019)，双击或按 `Enter` 保留标签，复用 ST-017 的文档实例、草稿及撤销历史。`Ctrl+2` 返回编辑区。
- **Refresh Folder**：重新读取选中目录；选中文件时刷新其父目录。刷新会收起下级目录，不会替换已经打开的正文。外部变化复核见 [ST-021](#st-021)。
- **Locate Current File**：按当前文件的项目相对路径逐层展开，滚动到目标行。未命名草稿不可定位，项目外文件不展开。**Copy Relative Path** 复制选中项相对项目根的路径，以 `/` 分隔，根目录为 `.`。
- **取消与重试**：目录显示 `Loading…` 时收起即可取消；权限不足或目录失效会显示 `Retry`，查看状态栏原因，修复后再次展开。切换项目或收起父目录会取消相关读取，迟到结果不能重新展开节点。
- **边界**：受限模式可浏览，不执行项目程序。树内符号链接、Windows 目录联接及特殊文件标为 `Skipped`，不会沿链接递归。读取前校验根目录身份，通过 `os.Root` 访问项目内路径。若项目根已被替换，请重新打开项目。

**验证**：[枚举与根身份](../internal/studio/workspace/directory_test.go)、[Viva 无头交互](../internal/studio/workbench/tree_test.go)和 [Windows 联接循环](../internal/studio/workbench/tree_windows_test.go)覆盖单层读取、取消、权限错误重试、迟到结果、键盘焦点、最小窗口、万行虚拟滚动、复制路径、定位、保存和复用草稿。原生桌面尚未人工复验。

**万文件实测**：Windows 11 x64，Go 1.27.5，开发版无头工作台，2026-12-29。临时目录内创建 10,000 个空文件，在全包回归中首次打开至首屏可浏览为 77.3 ms，刷新至首屏为 122.3 ms。计时包括目录枚举、排序和首屏布局，不含创建或清理样例、原生 GPU 呈现。两次测量都可能命中操作系统缓存，未清空系统缓存，不作为冷启动数据。

```powershell
go test -tags dev ./internal/studio/workspace ./internal/studio/workbench -run '^TestST018' -count=1 -v
# 另测真实目录，测试结束后清理临时文件
$env:STUDIO_TEST_TREE_10K = '1'
go test -tags dev ./internal/studio/workbench -run '^TestST018RealDirectory10K$' -count=1 -timeout 180s -v
Remove-Item Env:STUDIO_TEST_TREE_10K
```

<a id="st-019"></a>

## ST-019 多标签编辑

- **预览与保留**：单击项目树中的文件，眼睛图标和斜体标题标识预览标签。每个窗口最多有一个预览。下一次单击其他新文件时，读取成功才替换旧预览。编辑、保存、拖动、双击标签或选择 **Tab Actions → Keep Open** 都会保留它，撤销到保存点也不会恢复为预览。双击树中的文件、按 `Enter`、`Ctrl+O` 或 `F12` 跨文件跳转会打开或复用普通标签。已有普通标签不会变回预览。
- **切换与排序**：单击标签或从 **Open Documents** 切换，标签和左侧列表共用文档顺序。拖到目标标签上调整位置，`Esc` 取消。标签栏放不下时可横向滚动或使用 `Shift` 加滚轮。左右箭头 **Back / Forward** 按访问历史切换，重排不改变历史，关闭的实例会从历史移除。最多保留 128 条访问记录。
- **同名文件与状态**：同名文件追加可区分的上级目录，悬停显示完整路径。实心圆表示有修改，时钟表示正在保存，警告图标表示保存失败。每份文档独立保留选区、滚动位置、折叠、临时缩放和撤销历史。磁盘只读文件可编辑后另存。可用 `Ctrl+\` 打开第二个编辑区；多文档语言同步及工作区问题列表见 [ST-020](#st-020)。
- **关闭与重开**：标签上的 `×` 可直接关闭非活动标签，`Ctrl+W` 关闭当前标签。右侧 `…` 打开 **Tab Actions**，可关闭其他标签或全部标签。未保存确认、保存失败和冲突处理沿用 ST-017。`Ctrl+Shift+T` 或 **Reopen Closed Tab** 从磁盘重开最近关闭的文件并分配新实例。若旧设置已占用该快捷键，优先保留原绑定。重开记录只保留最近 32 个已命名文件的路径，不保留放弃的修改、未命名草稿或被替换的预览；切换项目或退出后清空。

**验收与复现**：[Viva 无头标签测试](../internal/studio/workbench/tabs_test.go)覆盖预览读取失败、读取期间编辑、双击固定、拖动与取消、同名文件的独立选区和滚动、后台标签保存、关闭冲突、重开和最小窗口。另用[真实 gopls](../internal/studio/workbench/gopls_test.go)检查从脏文档跳转到新标签并返回。未做原生桌面人工复验。

```powershell
go test -tags dev ./internal/studio/settings ./internal/studio/workbench -run '^TestST019' -count=1 -v
# 三轮各打开并关闭 100 个文件，另测真实 F12 跳转（需安装受支持的 gopls）
$env:STUDIO_TEST_TABS_100 = '1'
$env:STUDIO_TEST_GOPLS = (Get-Command gopls -CommandType Application).Source
go test -tags dev ./internal/studio/workbench -run '^Test(ST019HundredTabs|GoplsWorkspace)$' -count=1 -timeout 180s -v
Remove-Item Env:STUDIO_TEST_TABS_100
```

<a id="st-020"></a>

## ST-020 多文档语言同步

按 [ST-010](#st-010-接入-gopls) 的方式显式指定 `-gopls`、`-lsp-root` 和首个文件。仅对可信工作区启用。再用 `Ctrl+O` 打开同一模块的其他 Go 文件，不需要为每个标签启动服务。切换标签不会重新打开或关闭语言服务中的文件。**Open Folder** 仍会提示结束命令行配置的工具会话。

1. 在同一包的 `model.go` 中添加 `type Draft struct { CrossFileField int }`，不要保存。
2. 切换到 `consumer.go`，在函数内输入 `_ = Draft{}.Cro`，按 `Ctrl+Space`，选择 `CrossFileField`。把光标放在字段名中按 `F12`，应回到 `model.go` 的未保存声明。按标签栏 **Back** 回到使用处，两个文件都保留修改。
3. **Problems** 汇总所有打开文档中的当前诊断，按文件显示标题。点击问题切换标签并定位；空诊断只清除对应文件的服务标记，**Check Go syntax** 仍只检查活动文档。服务未提供版本号时，只能按连接和当前已同步的 URI 归属诊断，无法证明其计算所用版本。

**同步范围**：状态栏显示纳入同步的 Go 文件数及超限暂停数。没有磁盘路径的草稿、非 Go 文件、工作区外文件和只授权跳转的依赖目录不发送正文。超过 4 MiB 的文档暂停语义分析，不影响其他文件，缩小后恢复。预览替换、关闭和另存时只移除对应实例的旧 URI。后台保存会通知实际写入的快照，更新的草稿仍保留在编辑器和服务中。服务重启后，从当前打开的最新已提交内容恢复，不写回磁盘。

**验证**：[协议测试](../internal/studio/lsp/multidoc_test.go)覆盖交错同步、延迟诊断、请求取消、重开及恢复优先级。[工作台测试](../internal/studio/workbench/multidoc_test.go)覆盖后台保存、另存、预览替换、Problems 跨文件跳转和 100 个标签共用一个服务。使用 gopls v0.25.0 与 Viva 无头工作台验证了上述未保存字段补全、中文和 emoji 坐标、F12 及返回，另测强制中断后恢复两份草稿。未进行原生桌面人工验收。

```powershell
$env:STUDIO_TEST_GOPLS = (Get-Command gopls -CommandType Application).Source
go test -tags dev ./internal/studio/lsp ./internal/studio/workbench -run '^Test(ST020.*|ST014GoplsRecovery|GoplsWorkspace)$' -count=1 -timeout 180s -v
```

<a id="st-021"></a>

## ST-021 文件监听

桌面工作台在后台轮询打开的文档和已展开的目录。每轮结束约 2 秒后复查；目录内容不同时重新读取，失焦后提前复核。比较磁盘版本而非文件名，保存时仍执行写入前校验。外部改写或删除时，**Keep Editing** 保留正文且不接受新的保存基线，**Compare** 对比磁盘和缓冲区，**Reload** 从磁盘重读，**Save Copy** 另存到不存在的路径。比较沿用两份正文合计 512 KiB 上限；文件已删除时请另存。

<a id="st-022"></a>

## ST-022 项目文件操作

右键树节点或点 **Project ⌄**。**New file / New folder** 输入项目相对路径；**Rename / Move** 输入完整目标相对路径，或把节点拖入目录后确认。拒绝覆盖同名目标、移入自身子目录或跳出项目。**Recycle** 在 Windows 使用系统回收站，不走永久删除后备路径。删除前先保存或关闭有修改的文件。保存或调试期间先结束相关操作。移动文件夹后，打开的草稿、标签、断点和语言同步路径一起更新，不修改 Go 引用。

<a id="st-023"></a>

## ST-023 分栏、会话和草稿

- `Ctrl+\` 或 **Tab Actions → Open in Other Group** 打开第二视图。拖动分隔条调整宽度，在标签间拖动或用 **⇄** 移动，**⊟** 合并。`Ctrl+W` 关闭当前视图。两栏共享正文、撤销、保存和 LSP，光标和滚动独立。
- 正常退出或切换项目后，重新打开相同根目录会恢复项目内文件、分栏、选区和滚动位置。会话按根路径与磁盘身份区分，不保存信任、终端或正文。缺失和越界路径跳过；恢复上限为 500 份文件、约 128 MiB 正文。
- **Settings → Draft snapshots** 默认开启。私有目录 `sessions/<项目标识>/drafts` 中按文档保存已提交的未保存版本，约每秒合并一次；关闭开关会清理当前会话的自动快照。系统中止后最多恢复至最后一次成功发布的快照。重开项目后逐份 **Compare / Restore / Save As / Later / Discard**，暂缓保留到以后处理。没有匹配磁盘基线时恢复到未命名缓冲区，不自动覆盖文件。

**正常重启验证**：`TestST023LayoutAndRecovery` 保存双栏同文件和不同选区，重新加载布局并检查文档去重、位置和受限权限。另测外部改写后的草稿只能恢复为副本。

**异常退出验证**：`TestST023AbnormalExit` 在独立配置目录启动子进程，编辑两个不同目录下的同名文件，等待两个快照发布，留下未写完的临时文件并异常退出。重启后验证只加载两份完整快照、正文分别为未保存状态、两份原始文件均未变动。未模拟真实断电和磁盘满。

<a id="st-024"></a>

## ST-024 文件内查找替换

`Ctrl+F` 查找、`Ctrl+R` 替换；`F3 / Shift+F3` 跳转，支持大小写、Unicode 整词、Go 正则和打开查找栏时的选区。正则替换可用 `$1` 等捕获组。**All** 用一次撤销恢复正文和原有换行。超过 10 万个结果时请缩小范围。

<a id="st-025"></a>

## ST-025 快速打开与项目搜索

`Ctrl+Shift+N` 按路径模糊查找，`Ctrl+Shift+F` 搜索正文。方向键选择、回车打开。目录相对项目根，包含和排除模式可用逗号分隔；**Settings → Search exclusions** 可设置默认排除项。支持常用 `.gitignore` 规则和 **Include ignored**，不调用 Git，不跟随目录链接。按文件展示前 1,000 个结果，打开文档使用当前缓冲区；过期命中请重新检索。此处不支持跨文件替换。

<a id="st-026"></a>

## ST-026 原生终端

信任项目后，`Alt+F12` 显示终端，显式点 **+ PowerShell** 或 **+ CMD** 才创建会话。目录右键 **Open Terminal Here** 在该处启动。拖选后 `Ctrl+C` 复制，无选区时发送中断。支持粘贴、滚轮、字号调整和关闭。隐藏面板不停止进程；撤销信任、关闭或切换项目结束所属会话。Windows 复用 `localshell` 和 `term`，分发时需包含 [ConPTY 文件与许可](../internal/localshell/conpty/NOTICE.md)。

<a id="st-027"></a>

## ST-027 Go 工具发现

打开文件夹后，进入 **Services → Go Settings** 或在设置中搜索 `go tools`。受限时只查路径；**Trust Once** 后显式点 **Detect & restart** 探测版本、配置 Delve，并重新同步打开的 Go 文档。项目命令行可传 `-go`、`-gopls`、`-dlv` 的绝对路径。其次是项目设置、用户设置、PATH、已验证 Go 的 GOBIN 和 GOPATH/bin、常见安装目录。显式路径失效不静默回退；拒绝项目内的程序。设置里的检测按钮会应用当前设置。

```powershell
go test ./internal/studio/... ./cmd/studio -count=1
$env:STUDIO_TEST_GOPLS = (Get-Command gopls -CommandType Application).Source
$env:STUDIO_TEST_DLV = (Get-Command dlv -CommandType Application).Source
go test -tags dev ./internal/studio/workbench -run '^Test(ST02[1-7].*|GoplsWorkspace|DelveWorkspace)$' -count=1 -timeout 180s -v
```

[工作台回归](../internal/studio/workbench/milestones_test.go)和[工具探测测试](../internal/studio/languages/golang/discovery_test.go)不替代 ST-028。原生输入法、跨屏 DPI、Windows 回收站交互、打包产物和完整压力与故障测试仍需单独验证。
