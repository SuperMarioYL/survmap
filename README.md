[English](./README.en.md) | **简体中文**

<p align="center">
  <a href="https://survmap.lei6393.com">Website</a> ·
  <a href="https://github.com/SuperMarioYL/survmap">GitHub</a> ·
  <a href="https://gitee.com/SuperMarioYL/survmap">Gitee 镜像</a>
</p>

<picture>
  <source media="(max-width: 600px) and (prefers-color-scheme: dark)" srcset="./assets/presentation/hero-mobile-dark.svg">
  <source media="(max-width: 600px)" srcset="./assets/presentation/hero-mobile-light.svg">
  <source media="(prefers-color-scheme: dark)" srcset="./assets/presentation/hero-dark.svg">
  <img src="./assets/presentation/hero-light.svg" width="960" alt="Survmap 品牌图：会话编辑收敛到 HEAD 存活">
</picture>

# survmap

**看清记录的编辑哪些留在 HEAD。**

Survmap 解析已保存的 Claude Code 会话 JSONL，抽取每个 assistant turn 的文件编辑（Write、Edit、MultiEdit、NotebookEdit），把每轮新增的实质内容行与仓库当前 HEAD 比较，逐轮给出 survived、churned、partial 或 skipped。终端表格、红绿热力图和可分享的独立 HTML 报告都来自同一个本地归因核心——不调用模型，不上传会话或代码。

<p align="center">
  <a href="./LICENSE"><img src="https://img.shields.io/github/license/SuperMarioYL/survmap?color=5E5CE6&style=flat" alt="license"></a>
  <a href="https://github.com/SuperMarioYL/survmap/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/SuperMarioYL/survmap/ci.yml?branch=main&label=ci&color=0071E3" alt="ci"></a>
  <a href="https://goreportcard.com/report/github.com/SuperMarioYL/survmap"><img src="https://goreportcard.com/badge/github.com/SuperMarioYL/survmap" alt="go report"></a>
  <img src="https://img.shields.io/badge/Go-1.24-00ADD8?logo=go&logoColor=white" alt="go">
  <a href="https://gitee.com/SuperMarioYL/survmap"><img src="https://img.shields.io/badge/Gitee-mirror-C71D23?logo=gitee&logoColor=white" alt="gitee mirror"></a>
</p>

## 为什么需要它

跑完一个长会话，最终 diff 只留下结果，中间哪几轮被保留、哪几轮写完又被回滚或改写（白改）无从分辨。Survmap 在会话结束后按**每轮编辑是否仍在 HEAD**打分，把回放展开成逐轮报告：

- **逐轮归因** — 每个分数都能回到具体 turn 和具体文件行，而不是一个笼统的会话总分。
- **内容证据** — 每个计分行记录 HEAD 路径、行号和尽力解析的 commit SHA；存活判断来自 git HEAD，可机器检验。
- **全程本机** — 纯 Go 读取仓库（go-git，不依赖宿主 git CLI），不调用模型，不需要网络。
- **输出可分享** — 终端红绿热力图之外，`--html` 导出内联 CSS 的单文件报告。

存活不等于价值：一行可能只是没人动才留在 HEAD。Survmap 报告的是内容存留信号，适合用来定位值得回看的轮次，而不是给开发者排名。

## 架构

<picture>
  <source media="(max-width: 600px) and (prefers-color-scheme: dark)" srcset="./assets/presentation/architecture-mobile-dark.svg">
  <source media="(max-width: 600px)" srcset="./assets/presentation/architecture-mobile-light.svg">
  <source media="(prefers-color-scheme: dark)" srcset="./assets/presentation/architecture-dark.svg">
  <img src="./assets/presentation/architecture-light.svg" width="960" alt="Survmap 架构图：会话解析器 → 归因核心 → 渲染器">
</picture>

一个单文件二进制、三个进程内模块，无微服务：

- **Session parser**（`internal/session`）— 读取 Claude Code JSONL，关联 `tool_use` 与 `tool_result`，提取每轮文件编辑及新增行。
- **Attribution core**（`internal/attribution`）— 对每轮新增行按文件与 HEAD 做有序内容匹配，每行每个会话最多被认领一次，汇总为 survived / churned / partial / skipped。
- **Renderer**（`internal/render`）— 逐轮表格、红绿热力图、最小 bubbletea 交互 viewer 与独立 HTML 报告。

| 组件 | 职责 |
| --- | --- |
| `Transcript edits` | internal/session |
| `HEAD content` | internal/git |
| `Ordered line matches` | internal/attribution |
| `Score / heatmap / HTML` | internal/render |

计入规则：

- `Write` 与 `NotebookEdit` 以完整新内容作为新增行；`Edit` 与 `MultiEdit` 只把 `new_string` 中相对 `old_string` 真正新增的行计入，重复的上下文行不算新增。
- 空行和单独花括号不参与计分；行末空白在比较时忽略。
- 同一 HEAD 行在一个会话中最多被认领一次，后续轮次重复添加相同内容不会重复算作存活。
- `tool_result` 带 `is_error:true` 的被拒绝编辑不会成为 turn；no-op 编辑被跳过；每行开头的 UTF-8 BOM 会在解析前剥离。
- 编辑路径统一规范为仓库相对路径，支持绝对路径、不同相对拼写和符号链接；HEAD 中不存在的文件计为全部 churned，git 对象读取失败则直接报错退出。
- `--html` 通过目标目录临时文件加原子重命名写入，失败不会破坏上一份有效报告。

## 安装

需要 Go 1.24（与 `go.mod` 一致）。

- **下载二进制** — 从 [GitHub Releases](https://github.com/SuperMarioYL/survmap/releases) 获取 linux / darwin / windows 的 amd64 / arm64 归档（Windows 为 zip），并用同页 `checksums.txt` 校验。
- **go install** — `go install github.com/SuperMarioYL/survmap@latest`
- **源码构建** —

```bash
git clone https://github.com/SuperMarioYL/survmap.git
cd survmap
go build .
```

## 快速上手

仓库自带一个两轮合成编辑示例，先从仓库根目录运行演示：

```bash
go run ./examples/presentation-demo
```

```text
turn-1: partial; survived=1 churned=1
turn-2: churned; survived=0 churned=1
total: 1/3 substantive lines present
```

再用真实 CLI 对同一份示例会话跑一遍；`examples/repo/` 提供 HEAD 文件，提交到临时仓库后即可评分：

```bash
go build .
rm -rf /tmp/survmap-demo && mkdir -p /tmp/survmap-demo
cp examples/repo/main.go examples/sample.jsonl /tmp/survmap-demo/
(cd /tmp/survmap-demo && git init -q && git add . && git -c user.name=demo -c user.email=demo@example.com commit -qm init)
./survmap score examples/sample.jsonl --repo /tmp/survmap-demo
./survmap heatmap examples/sample.jsonl --repo /tmp/survmap-demo
```

`score` 打印逐轮表，`heatmap` 把同样的存活数字画成红绿条形：

<details>
<summary>示例输出（HEAD 短 SHA 随你的提交变化）</summary>

```text
$ ./survmap score examples/sample.jsonl --repo /tmp/survmap-demo
Survmap — survival attribution for examples/sample.jsonl against HEAD ab199da

TURN   FILE                                       TOOL         ADD  SURV  CHRN  STATUS
────────────────────────────────────────────────────────────────────────────────────────────────
1      main.go                                    Write          8     6     2  partial
2      main.go                                    Edit           2     0     2  churned
────────────────────────────────────────────────────────────────────────────────────────────────
Session: 2 turns · 6/10 lines survived (60.0%) · 1 wasted turns (50.0% of scored)
=> 40% of added lines were churn (1 of 2 turns all-churned).

$ ./survmap heatmap examples/sample.jsonl --repo /tmp/survmap-demo
Survival heatmap — examples/sample.jsonl vs HEAD ab199da

  1 ██████████████████░░░░░░    6/8    partial  main.go
  2 ░░░░░░░░░░░░░░░░░░░░░░░░    0/2    churned  main.go
════════════════════════════════════════════════════════════
6/10 lines survived (60.0%)  ·  40% churn
```

</details>

## 实际运行示例

<picture>
  <source media="(max-width: 600px) and (prefers-color-scheme: dark)" srcset="./assets/presentation/process-mobile-dark.svg">
  <source media="(max-width: 600px)" srcset="./assets/presentation/process-mobile-light.svg">
  <source media="(prefers-color-scheme: dark)" srcset="./assets/presentation/process-dark.svg">
  <img src="./assets/presentation/process-light.svg" width="960" alt="Survmap 处理过程图：两轮编辑的存活与白改判定">
</picture>

每轮判定都来自上面的演示命令：三条提供的实质行中只剩一条，turn-1 为 partial，turn-2 为 churned。

```text
turn-1: partial; survived=1 churned=1
turn-2: churned; survived=0 churned=1
total: 1/3 substantive lines present
```

完整命令、输出和范围说明保存在 [docs/demo-results.json](./docs/demo-results.json)，输入与复现代码随仓提供。`assets/demo.gif` 是仓库早期录制的终端演示；[assets/demo.cast](./assets/demo.cast) 记录了当前 CLI 对同一示例的真实输出，可用 `asciinema play assets/demo.cast` 回放，`docs/demo.tape` 是对应的 vhs 录制脚本。

![终端演示](./assets/demo.gif)

## 用法

```bash
survmap score <session.jsonl> --repo /path/to/your/repo
survmap heatmap <session.jsonl> --repo /path/to/your/repo
survmap heatmap <session.jsonl> --repo /path/to/your/repo --interactive
survmap heatmap <session.jsonl> --repo /path/to/your/repo --html survival.html
```

真实 Claude Code 会话通常位于 `~/.claude/projects/<project>/<session>.jsonl`。

| 命令 / 参数 | 作用 |
| --- | --- |
| `survmap score <session.jsonl>` | 输出逐轮 survived / churned / partial / skipped 表与会话汇总（含 churn 百分比） |
| `survmap heatmap <session.jsonl>` | 输出红绿存活热力图与底部汇总行 |
| `survmap heatmap ... --interactive` | 在终端用最小 bubbletea viewer 查看热力图，`q` / `esc` / `ctrl+c` 退出 |
| `survmap heatmap ... --html <path>` | 写出内联 CSS、无外部资源的独立 HTML 报告；同名目标会被原子替换 |
| `-r, --repo <path>` | 仓库 worktree 根目录，默认 `.` |
| `--version` / `--help` | 打印版本或命令帮助 |

`score` 只读取仓库和会话日志，不写文件；`heatmap --html` 只写你指定的报告路径。参数错误或 git 读取失败会以非零状态退出。

## 配置

- `--repo` / `-r` 指定仓库根目录，默认 `.`；评分只读取已提交的 **HEAD** 内容，不读取工作区未提交修改。会话里的编辑不必是 commit——Survmap 只问“这一轮加的行现在是否还在 HEAD 的文件里”。
- 只处理单个仓库的单个会话；`--html` 报告的样式全部内联，不加载远程字体、脚本或图片。
- 匹配按文件在会话范围内有序进行，每行每个会话只消费一次；空行、单独花括号不参与计分，行末空白忽略。
- 当前解析器实现 Claude Code 的 `tool_use` 记录形状（`Write` / `Edit` / `MultiEdit` / `NotebookEdit`）；无法解析的 JSONL 行被跳过，超长行（单行 >32MB）会报错。
- blame 证据是内容键控的尽力遍历（最多回溯 1000 个提交）：它能给出 HEAD 行的来源提交，但不是逐行 positional diff；HEAD 对象本身读取失败会中止评分。

## 集成与职责分工

<picture>
  <source media="(max-width: 600px) and (prefers-color-scheme: dark)" srcset="./assets/presentation/integrations-mobile-dark.svg">
  <source media="(max-width: 600px)" srcset="./assets/presentation/integrations-mobile-light.svg">
  <source media="(prefers-color-scheme: dark)" srcset="./assets/presentation/integrations-dark.svg">
  <img src="./assets/presentation/integrations-light.svg" width="960" alt="Survmap 输入与输出集成图">
</picture>

以下路径均已有源码实现。按任务选择输入，并把生成的报告与项目一起保存：

| 路径 | 已实现职责 |
| --- | --- |
| Claude Code JSONL | 记录的文件编辑调用（Write / Edit / MultiEdit / NotebookEdit） |
| Git HEAD | 当前已提交文件内容与内容键控 blame 证据 |
| Terminal view | 逐轮表格、红绿热力图与最小交互 viewer |
| HTML | 内联 CSS 的单文件可分享报告 |
| Release archives | linux / darwin / windows × amd64 / arm64，附 `checksums.txt` |

与 `git blame` 的分工：`git blame` 给每行最后一次修改的提交；Survmap 把每个 assistant turn 的整批新增行映射到 HEAD 的内容存留，输出 turn 级存活比。二者使用同一 oracle（git HEAD），但粒度不同——Survmap 的分数是内容匹配信号，不会把 turn 硬绑到某个 commit。

## 限制与路线图

已知限制：

- 内容存活不等于生产力或价值；相似内容也可能因无关原因存在。
- 解析器支持 Claude Code 的 tool-use 轨迹形状；任意 Codex 或其他 agent 轨迹不在当前支持范围。
- 离线示例显式提供合成 HEAD 行，不测试真实仓库的历史遍历。
- 只比较已提交 HEAD，不包含工作区改动；每次分析单仓库单会话。
- blame 的 commit 归属是内容键控的尽力结果（最多回溯 1000 个提交），不是完整 `git blame`。

路线图（当前 OSS 版本**未实现**）：

- [x] m1 — 会话解析、HEAD 归因核心与 `survmap score`
- [x] m2 — 红绿热力图、最小交互 viewer 与 `--html` 独立报告
- [ ] m3 — Survmap Team 团队 ROI 仪表盘、可选本地 LLM 自然语言摘要与 SRE GPU 花费对账 hook
- [ ] 更广的轨迹适配器（如 Codex）、跨 repo / monorepo 级归因、更丰富的改写深度分析

## 团队版（路线图）

开源 CLI 在本机永久免费，会话日志与仓库内容不会离开本机。**Survmap Team** 是规划中的私有化付费面：托管私有化部署、按会话 / 开发者 / repo 汇总存活比的团队 ROI 仪表盘，以及把白改轮次折算成私有 GPU ¥/卡时的 SRE 对账报告。它不是把数据上传到云的 SaaS；当前仓库尚未包含这些团队功能。

## FAQ

**survmap 算的是哪个 git？会话改了未提交的文件怎么办？**

oracle 是 `--repo` 指向仓库的当前 HEAD。会话里的编辑不必是 commit；Survmap 只判断这一轮新增的行是否仍存在于 HEAD 的文件中。未提交的工作区改动不参与评分——只有 HEAD 是可机器检验的锚点。

**存活归因和 git blame 有什么区别？**

`git blame` 给每行最后一次修改的 commit；Survmap 把每个 agent turn 的整批新增行映射到 HEAD 存活 / 白改，输出 turn 级存活比，而不是行级 blame。turn 不等于 commit，所以这是内容存活匹配（高提示性指标），不是把 turn 硬绑到 commit。

**Claude Code 原生上线每轮存活打分后 Survmap 怎么办？**

Survmap 的 oracle 是 git HEAD，不依赖某个平台的自报分数；本地可复现、可保留证据的报告在离线核对和跨工具会话场景仍有价值。当前实现对 Claude Code 的轨迹形状做了明确适配，其他轨迹需要各自适配器。

**我的会话日志 / 代码会离开本机吗？**

不会。评分全部在本机完成，不调用模型，不发网络请求；只有 `heatmap --html` 会在你指定的路径写报告。团队版规划同样是私有化部署，不是云 SaaS。

## 许可与贡献

MIT License，详见 [LICENSE](./LICENSE)。欢迎提 issue / PR；反馈问题时请提供最小输入、执行命令和实际输出。

<p align="center"><sub>MIT License · 独立维护者持有</sub></p>
