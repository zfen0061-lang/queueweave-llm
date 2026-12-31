# QueueWeave LLM

**让总达标数多 65 条，代价是对话达标数少 612 条，你会怎么选？** 用 3,921 条公开请求对比三种调度策略，服务时长采用模拟值。

[**直接重放这组实验**](https://zfen0061-lang.github.io/queueweave-llm/#replay=azure-later&lang=zh&workers=12&chat=24) · [下载与版本](https://github.com/zfen0061-lang/queueweave-llm/releases/latest) · [English](README.md) · [实验方法](docs/azure.md) · [验证记录](docs/verification.md)

点击「试试对话权重 1」。从权重 24 切到 1，总达标数从 1,644 升至 1,709，对话达标数从 1,500 降至 888。达标要求请求在 500 毫秒内收到首次输出且最终完成。无需注册、模型或 API 密钥。

点击「分享」可以只复制链接，也可以带上实验结果。对方打开后，浏览器会重新计算。链接只包含内置场景、语言、策略和数值设置。导入文件后，沿用其参数的实验也不会生成分享链接。

**换成自己的日志**　在实验台下载[时间戳 CSV 模板](examples/timings.csv)，选择「导入 JSON / CSV」。设 1 个并发槽位、4 个排队名额、65 毫秒目标和 4 个配额单位。样例中 FIFO 完成 2 条，DRR 完成 5 条。导入时自动扣除原排队时间并替换租户名。[查看格式和适用范围](docs/timings.md#用自己的日志回放)

想从源码启动时，在模块根目录运行 `go run ./cmd/queueweave serve -port 0`，用浏览器打开终端打印的本机地址。

![QueueWeave 离线实验台的双时间线与租户指标](docs/console.png)

## 一项可以被反驳的结果

QueueWeave 是一个 Go 多租户调度实验台。确定性回放用同一组输入比较调度结果，本机 HTTP 服务用真实并发连接检验排队、流式传输、取消与资源回收。二者共用一份[队列实现](internal/sched/queue.go)。

假设交互式对话有最低服务要求。能否保证对话达标数不低于 FIFO，同时让更多请求在 500 毫秒内收到首次输出且最终完成？

用 [Azure 公开请求](docs/azure.md)的前 2 分钟拟合两个类别的输出长度中位数。之后的 8 分钟用于从九组 DRR 权重和 FIFO 中选方案。冻结选择后，在接下来的 8 分钟重放另外 3,921 条请求。三种方案均设 12 个并发槽位、96 个等待名额、每轮配额 8。

| 后续窗口 | 对话达标 / 2,486 | 代码达标 / 1,435 | 全部达标 | 拒绝 | 已完成请求的首响应 P95 |
| --- | ---: | ---: | ---: | ---: | ---: |
| FIFO | 1,037 | 150 | 30.27% | 183 | 4,215 ms |
| DRR 等权 | 888 | 821 | 43.59% | 109 | 6,862 ms |
| DRR 对话权重 24，代码权重 1 | 1,500 | 144 | 41.93% | 291 | 9,019 ms |

**结论取决于目标。** 等权方案达标总数最多，但对话少了 149 条。选中的方案比 FIFO 多 457 条达标，也多拒绝了 108 条，整体尾延迟更高。若业务还要求拒绝数不恶化，这个方案就不能按原结论上线。[选择规则](docs/decision-plan.md)和[完整数字](evidence/decision.txt)可复核。

源数据提供到达时间和 token 数。服务时间采用透明的模拟公式，代码和对话作为两个逻辑租户。实验只覆盖相邻时间窗，无法据此推断真实 GPU、Azure 服务或其它业务的性能。

## 快速开始

已拿到单文件版时，直接用近期 Chrome 或 Edge 打开 `QueueWeave.html`。点击左侧「复现实验 · 3,921 条公开请求」，把对话权重从 24 改成 1，在「各租户表现」查看谁获益。无需登录、密钥、模型或联网。

使用源码时需 Go 1.23 或更高版本。运行时仅依赖 Go 标准库。以下命令均在仓库根目录执行。

```sh
go test ./...
go run ./cmd/queueweave replay
go run ./cmd/queueweave replay -in examples/validation.json
go run ./cmd/study -decision
go run ./cmd/streamcheck
```

本机交互版支持五路 SSE 请求。运行下面的命令后打开终端打印的本机地址。按 Ctrl+C 退出。回放参数与运行中的服务实例分开配置。

```sh
go run ./cmd/queueweave serve -port 8787 -policy drr -workers 4 -queue 96
```

构建本机程序与单文件离线页。离线页嵌入 Go WebAssembly、对应运行时和本地资源。可在桌面直接打开。

```sh
go build -trimpath -buildvcs=false -o QueueWeave.exe ./cmd/queueweave
go run ./cmd/offline -out QueueWeave.html
```

## 复现与验证

| 想验证的内容 | 可复现入口 | 进一步阅读 |
| --- | --- | --- |
| FIFO、RR、加权 DRR 如何选出下一条请求 | `go test ./internal/sched -run TestQueuesAgainstModel` | [队列结构、跨轮额度与取消](docs/scheduling.md) |
| 同一毫秒发生完成、过期与新到达 | `go test ./internal/sim -run TestSimultaneousEvents` | [离散事件顺序与手算样例](docs/replay.md) |
| 流式传输中取消或超时 | `go run ./cmd/streamcheck` | [服务生命周期](docs/gateway.md) · [检查器](docs/streamcheck.md) |
| 突发、平稳、时限、成本低估四种负载 | `go run ./cmd/study` | [32 种子配对实验](docs/study.md) · [原始分组数据](evidence/paired.csv) |
| 预测输出长度的方法会怎样改变结果 | `go run ./cmd/study -azure` | [时间划分与模型](docs/azure.md) · [容量实验数据](evidence/azure.csv) |
| 固定目标后在另一时间段复查 | `go run ./cmd/study -decision` | [权重选择与约束](cmd/study/decision.go) |

## 输入与输出

```sh
go run ./cmd/queueweave replay -scenario burst -seed 17 -format config > frozen.json
go run ./cmd/queueweave replay -in frozen.json -format json > result.json
go run ./cmd/study -csv > study.csv
```

使用 UTF-8 输出的终端，例如 PowerShell 7 或 Bash。`-format config` 固化参数和请求，`-format trace` 只保留请求。`-format json` 导出三种策略的全部结果。指定 `-in` 时，调度参数放进配置文件。也可从离线页直接导入、导出。

- 接受配置对象或请求数组。[5 条手算样例](examples/hand-trace.json)和[有限队列样例](examples/limits.json)可以直接导入。
- 上限 6 MiB、20,000 条请求、64 个租户。字段名区分大小写，拒绝重复键、空值、未识别字段和重复请求 ID。文本 ID 与租户分别最多 96、64 个 UTF-8 字节。详细范围见[回放契约](docs/replay.md)。
- 成功达标要求完整结束且首次输出不晚于目标，分母为所有到达的请求。拒绝和超时都算未达标。回放的 P95 分母只包含完成请求，使用最近秩法，空样本返回 `null`。
- 指纹对按输入顺序序列化的请求列表计算，包含成本，不含调度参数。比较两次回放请同时保留配置、指纹和程序版本。

## 代码导航

| 模块 | 实现 |
| --- | --- |
| [internal/sched](internal/sched) | 多租户链表队列、任务索引、加权额度、跳过空转轮次 |
| [internal/sim](internal/sim) | 索引最小堆、虚拟时钟、确定性同刻顺序、独立参考实现测试 |
| [internal/gateway](internal/gateway) | 固定并发池、取消传播、SSE、过载响应和统计快照 |
| [internal/arrival](internal/arrival) | 公开轨迹裁切、历史校准、未来信息隔离 |
| [internal/lab](internal/lab) | 接收、校验与汇总，生成三个策略的完整比较 |
| [internal/desk](internal/desk) · [cmd/browser](cmd/browser) | 双语界面和 WebAssembly 桥，前端不重写调度算法 |
| [cmd/study](cmd/study) · [cmd/streamcheck](cmd/streamcheck) | 配对实验与真实本机 HTTP 流检查 |

源码采用 [MIT 许可](LICENSE)。Azure 数据摘录采用 CC BY 4.0。数据与运行时来源见 [NOTICE](NOTICE.md)。
