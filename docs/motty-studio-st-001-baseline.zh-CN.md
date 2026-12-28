# ST-001 · Windows 开发环境与启动基线

验证日期：2026-12-24（UTC+08:00）。平台：Windows 11 Pro x64，构建 `26300.10251`。

## 工具链

| 工具 | 可执行文件 | 实测版本 |
| --- | --- | --- |
| Git | `D:\softs\Git\ucrt64\bin\git.exe`（Git Bash） | `2.56.0.windows.3` |
| Go | `D:\Go\bin\go.exe` | `go1.27.5 windows/amd64` |
| gopls | `%USERPROFILE%\go\bin\gopls.exe` | `v0.25.0` |
| Delve | `%USERPROFILE%\go\bin\dlv.exe` | `1.28.0` |
| Node.js（后续） | `D:\fnm\node-versions\v24.22.1\installation\node.exe`（fnm 当前版本的实际路径） | `v24.22.1` |
| Java（后续） | `C:\Program Files\java\jdk1.8.0_231\bin\java.exe` | `1.8.0_231`，64 位 |
| Python（后续） | `D:\softs\Python\python.exe` | `3.15.1` |

Go 满足 [`go.mod` 的 `1.26.11` 最低要求](../go.mod#L3)。本次有效构建环境为 `GOOS=windows`、`GOARCH=amd64`、`CGO_ENABLED=0`，未安装或切换工具。gopls 和 Delve 仅核验了路径与版本；语言服务和调试会话分别留待 ST-010、ST-012。Java 记录只代表现有 PATH，不代表满足 JDT LS 的运行要求。

## 源码配对

- Motty：`283281b38071babb0e04bd8b27b312cb977972b4`，`git describe` 为 `v0.5.5-2-g283281b3`。
- Viva：`../viva`，模块 `github.com/vivaui/viva`，提交 `cd9aa3176439f87c40c750761fbe82dedf08c5d6`。工作区干净，提交与 [Motty CI 的 `VIVA_REF`](../.github/workflows/tests.yml#L36) 完全一致，未切换提交。
- 构建使用 [`go.mod` 的本地替换](../go.mod#L44)，未修改 Motty 或 Viva 的源码、模块版本或 CI 配置。

## 现有 Motty Dev 本机启动

本次分两步执行 `go build -tags dev` 和直接运行生成的 `.exe`，等效于使用同一开发标签编译并启动 `./cmd/motty`。用可执行文件旁的空目录 `motty-dev-data` 启用便携配置。日志和新数据库确认写入这个目录，未导入现有配置。

| 检查项 | 实测结果 |
| --- | --- |
| Windows 原生构建 | `go build -tags dev -o <临时目录>\motty-dev.exe ./cmd/motty` 退出码 `0`，耗时约 2 分 16 秒（单次记录，不作为性能基准） |
| 启动信号 | `18:16:23 motty: started pid=42432` |
| 原生窗口 | 实际窗口标题 `Motty Dev`；截图确认主机页、导航和空状态完整渲染。日志确认使用硬件 Direct3D 11，呈现方式为 DirectComposition |
| 基本交互 | 在开发版「调试」页通过 Windows UI Automation 将示例滑块从 `40` 调到 `55`，回读 `55`，验证通过 |
| 正常退出 | `18:22:42 motty: exiting normally`，进程退出码 `0` |

首次通过 Orca 的 `launch-app` 启动时，启动器报告 `app_launch_failed`（进程退出），未生成便携配置日志。随后从终端直接执行同一二进制，完成了上述验证。成功启动时另有 `Hot key is already registered` 警告，表示「呼出或隐藏窗口」全局快捷键未注册；主窗口仍正常启动，未更改系统或现有 Motty 的快捷键。

### 复现

在 Motty 仓库根目录的 PowerShell 中执行。若设置了 `MOTTY_DATA_DIR`，请使用未设置它的新终端，以免覆盖便携目录。不要设置 `VIVA_HEADLESS`。

```powershell
$run = Join-Path $env:TEMP ('motty-st001-' + [guid]::NewGuid().ToString('N'))
$exe = Join-Path $run 'motty-dev.exe'
New-Item -ItemType Directory -Path (Join-Path $run 'motty-dev-data') -Force | Out-Null
go build -tags dev -o $exe ./cmd/motty
if ($LASTEXITCODE -ne 0) { throw 'Motty Dev 构建失败' }
& $exe
```

查看 `$run\motty-dev-data\logs\motty.log` 中的 `motty: started`，核对可见窗口和基本交互；验证结束后可从 `Motty Dev` 系统托盘菜单退出。本次原始日志和窗口截图（`home.png`、`debug-slider.png`）保留在本机临时目录 `%TEMP%\motty-st001.JNor0S`，未纳入仓库。

## 启动与数据目录测试

- 首轮 `go test -tags dev ./cmd/motty ./internal/datadir` 中，`internal/datadir` 通过，[`TestClaimIdentityFollowsALinkedPath`](../cmd/motty/launch_test.go#L242) 因临时目录含 Windows 8.3 短路径分量 `ADMINI~1` 失败（`cannot determine on-disk case`）。
- 只在复测进程中将 `TEMP` 和 `TMP` 指向使用完整路径的临时子目录，执行 `go test -tags dev -count=1 ./cmd/motty ./internal/datadir`，两个包均通过。未修改系统环境或测试源码；未运行全仓测试。
