# ST-006 · Studio 大文件基准

> 本文记录 ST-006 当时的 4 MiB 限制。ST-014 已支持打开、编辑和保存目标样例，当前结果与边界见 [M0 评审](motty-studio-st-014-review.zh-CN.md)。

结论：**10 万行（约 3.81 MiB）的 Go 样例经正常文档路径成功打开。** 热缓存下，已有工作台从打开请求到无头首帧的 P95 为 **74.12 ms**，原生窗口也可显示和操作。待优化的主要成本是首次排版，以及每次改动后为文本服务重建全量 UTF-8 字符串。**约 10 MiB / 10 万行的目标样例仍被当前 4 MiB 编辑上限拒绝**，所以没有该目标尺寸的首屏或交互达标结论。本任务没有修改产品上限或编辑器实现。

## 样例和测量口径

| 样例 | UTF-8 字节数 | 源码行数 | 用途 |
| --- | ---: | ---: | --- |
| `100KiB` | 102,400 | 2,561 | 普通文件对照，保留现有 Go 高亮 |
| `100KLines` | 3,999,976 | 100,000 | 每行不同的 Go 声明，包含中文、emoji 和组合字符 |
| `LongLine` | 1,048,576 | 1 | 无换行的超长注释，测横向滚动和编辑 |
| `10MiBTarget` | 10,485,760 | 100,000 | 验证当前产品拒绝打开，不进入计时 |

`100KLines` 另有一次 100 KiB 粘贴后撤销场景。源码末尾换行不计入额外的空白编辑行。样例由 [Go 生成器](../internal/studio/benchdata/fixtures.go) 产生，未提交大文件；超过 128 KiB 的 Go 文件沿用现有策略，不做词法着色。

- 环境：2026-12-24，Windows 11 Pro x64（构建 `26300`），Intel Core i5-1135G7 / 8 逻辑线程，31.75 GiB 物理内存，Go `1.27.5`（`windows/amd64`）。原生桌面为 1920×1080、100% 缩放，Intel Iris Xe，驱动 `32.0.101.7092`。
- 源码：Motty `283281b38071babb0e04bd8b27b312cb977972b4` 上的 ST-002～ST-006 未提交工作树，Viva `cd9aa3176439f87c40c750761fbe82dedf08c5d6`，未修改 Viva。未启动 LSP 或其他语言工具。
- [无头基准](../internal/studio/workbench/benchmark_test.go) 通过真实 Studio 文件 worker 和 Viva 页面路由，在 1080×680 的工作台中测量。先预热文件缓存，每次重新创建文档和编辑器；不测冷磁盘或进程启动。滚动为连续 64 逻辑像素步进；编辑从文档开头输入一个中文字符或粘贴 100 KiB，再撤销。每行指标均取 100 次操作。Windows 逐操作耗时用 QPC；无头结果不包含 GPU、系统输入队列或屏幕呈现。

## 实测结果

| 样例 | 打开 P50 / P95（ms） | 打开最大（ms） | 打开分配 B/op · allocs/op | 滚动 P50 / P95（ms） | 滚动分配 B/op · allocs/op |
| --- | ---: | ---: | ---: | ---: | ---: |
| `100KiB` | 4.938 / 7.523 | 15.07 | 2,206,066 · 10,863 | 0.067 / 0.096 | 152 · 12 |
| `100KLines` | 63.63 / 74.12 | 87.10 | 68,005,840 · 102,556 | 0.062 / 0.065 | 152 · 12 |
| `LongLine` | 16.73 / 20.12 | 23.45 | 9,635,927 · 1,019 | 0.072 / 0.165 | 152 · 12 |

| 样例及操作 | 编辑 P50 / P95（ms） | 撤销 P50 / P95（ms） | 编辑 + 撤销 B/op · allocs/op |
| --- | ---: | ---: | ---: |
| `100KiB` 输入 | 0.707 / 1.406 | 0.706 / 1.347 | 806,439 · 15,429 |
| `100KLines` 输入 | 1.828 / 2.649 | 1.393 / 2.295 | 8,012,425 · 31 |
| `100KLines` 粘贴 100 KiB | 4.117 / 5.679 | 2.249 / 3.592 | 10,025,692 · 3,328 |
| `LongLine` 输入 | 9.760 / 11.79 | 9.543 / 11.16 | 2,105,994 · 31 |

`B/op` 表示累计分配，不是峰值占用。另开一次 Go 堆采样（每 2 ms 采样；包括打开、输入、撤销，10 万行还包括粘贴和撤销），相对空工作台与样例生成器的基线，三个样例的**采样峰值增量**分别为 **1,492,664 / 37,951,832 / 7,262,608 B**。末尾主动 GC 后的堆增量分别为 **832,776 / 18,857,600 / 3,139,384 B**。采样峰值是下界，不是进程 RSS、GPU 内存或逐帧计时结果。

### 长帧和原生验证

单独启用 `VIVA_TRACE=1`，以下无头长帧使用 `paint + publish > 33 ms`，包含每组的预热帧，不参与上表的操作计时。

| 样例/操作 | trace 理由 | 帧数 | P95（ms） | 最慢（ms） | >33 ms |
| --- | --- | ---: | ---: | ---: | ---: |
| `100KLines` 打开 | `invalidate` | 101 | 49.789 | 131.232 | 72 |
| `100KLines` 滚动 | `scroll` | 101 | 0.737 | 1.261 | 0 |
| `100KLines` 粘贴和撤销 | `text` | 202 | 5.633 | 9.474 | 0 |
| `LongLine` 输入和撤销 | `text` | 202 | 15.891 | 22.517 | 0 |

最慢打开帧为 `w1 frame 32 reason=invalidate cpu=131.232ms`。细小 trace 耗时可能被 Windows 的计时精度记为零；滚动延迟以 QPC 逐操作报告为准。两组时间不可混作同一次测量。

Windows 原生验证使用同一 10 万行样例。进程打开后确认高行号文本可见，收起工具窗口后仍正确重排，随后正常退出。原生载入帧记录为 `w1 frame 4 reason=invalidate paint=41.907ms publish=0.000ms present=38.717ms`。`present` 是 Viva 从交帧到平台报告呈现的时间，不含此前读盘，也不是显示器扫描耗时。这里只采了单次原生载入，不把无头滚动或编辑 P95 当成真实 GPU 帧率或物理输入延迟。

对 `100KLines/InputUndo` 另取 `alloc_space` profile，约 90.5% 的采样分配沿 `app.TextStateOf → text.Editor.String → rebuildText`，不是滚动期间每帧复制全文件。优先验证能否减少**编辑后**的全文快照重建，以及是否能把首次全文件排版分段；没有证据要求先更换缓冲区。原始记录、堆和 CPU profile、原生截图留在本机 `%TEMP%\motty-st006.HXd5JP`，未纳入仓库。

## 复现

在仓库根目录、Windows Git Bash 中执行，`../viva` 使用与 CI 一致的提交。耗时对比时固定机器、窗口尺寸、Go 和 Viva，避免其他负载；不要在同一轮同时启用 trace、profile 或堆采样。

```bash
out=$(mktemp -d)
win=$(cygpath -aw "$out")
unset VIVA_TRACE
go test ./internal/studio/workbench -run '^$' -bench '^BenchmarkST006' -benchtime=100x -count=1 | tee "$out/bench.txt"
STUDIO_BENCH_HEAP=1 go test ./internal/studio/workbench -run '^TestST006Heap$' -v -count=1 > "$out/heap.txt"
# ST-014 起验证打开、修改、保存、重开；历史版本用 TestST006TargetExceedsCurrentDocumentLimit 验证拒绝。
go test ./internal/studio/workbench -run '^TestST014LargeDocument$' -v -count=1
```

单独收集并筛选 10 万行的连续滚动帧；`trace` 默认报告 CPU 侧的 `paint + publish`，对有原生呈现记录的帧还可选 `-metric present` 或 `-metric input-to-present`。

```bash
VIVA_TRACE=1 go test ./internal/studio/workbench -run '^$' \
  -bench '^BenchmarkST006Interaction$/^100KLines$/^Scroll$' \
  -benchtime=100x -count=1 > "$out/scroll.trace" 2>&1
go run ./tools/studiobench trace -reason scroll -budget 33ms "$win/scroll.trace"
```

其他 trace 组使用 `^BenchmarkST006Open$/^100KLines$`（筛 `invalidate`），或 `^BenchmarkST006Interaction$/^100KLines$/^PasteUndo$`、`^BenchmarkST006Interaction$/^LongLine$/^InputUndo$`（筛 `text`）。每组独立输出文件，否则预热或其他场景可能混入同一组。记录长帧时保留帧编号。

原生验证可在新建的临时配置目录运行。也可用 `fixture -kind 10MiBTarget "$win/target.go"` 生成目标样例，或用 `-kind LongLine`、`-kind 100KiB` 生成对应样例。生成器不覆盖已有文件。

```bash
mkdir "$out/roaming" "$out/local"
go run ./tools/studiobench fixture -kind 100KLines "$win/100k.go"
go build -tags dev -o "$win/studio-dev.exe" ./cmd/studio
VIVA_TRACE=1 APPDATA="$win/roaming" LOCALAPPDATA="$win/local" \
  "$out/studio-dev.exe" "$win/100k.go" > "$out/native.trace" 2>&1
```

要定位分配来源，另跑 `^BenchmarkST006Interaction$/^100KLines$/^InputUndo$`，加上 `-o "$win/profile.test.exe" -cpuprofile "$win/input.cpu" -memprofile "$win/input.mem"`。用 `go tool pprof -top -alloc_space "$win/input.mem"` 查看分配调用栈；profile 有采样误差，也包含预热和启动。功能测试和 benchmark 不把随机器环境浮动的耗时当作 CI 门槛。
