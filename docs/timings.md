# Replay completed requests from CSV

[中文说明](#用自己的日志回放) · [Five-row template](../examples/timings.csv) · [Open the lab](https://zfen0061-lang.github.io/queueweave-llm/?lang=en)

**Question to try** — If only one worker were available, would the second long job make a later request miss its deadline?

1. In the lab, select **Download timing CSV**. Open **Import JSON / CSV** and select that file.
2. Set workers to **1**, waiting capacity to **4**, the target to **65 ms** and the DRR quantum to **4**. Open Requests and compare the three policies. Find `req-2` and `req-3`.
3. Save **Replay input** to keep the experiment. The results CSV is an analysis table containing all three policies. It has different columns and is unsuitable as a new input.

The single-file page and hosted playground run the conversion in your browser. The native console uses the loopback Go service. For sensitive logs, use an offline copy and remove extra fields at the source.

```sh
go run ./cmd/queueweave replay -in examples/timings.csv -workers 1 -queue 4 -quantum 4 -target-ms 65
go run ./cmd/queueweave replay -in examples/timings.csv -format config
```

File names ending in `.csv` select this parser. JSON input, including `-in -`, retains its regular contract. The local HTTP endpoint accepts `POST /api/replay` with `Content-Type: text/csv`. Both return the same results as importing the CSV with the same settings.

## Input contract

Use one row per completed request, one clock, nonnegative integer milliseconds and exact, case-sensitive field names. Absolute Unix milliseconds and consistent relative timestamps both work. Each timestamp fits in a signed 64-bit integer.

| Column | Required | How it is used |
| --- | --- | --- |
| `tenant` | Yes | Any nonblank label. Aliases `tenant-1`, `tenant-2`, … in order of first appearance |
| `arrival_ms` | Yes | Subtract the earliest arrival in the file |
| `start_ms` | Yes | Dispatch time, including any wait that preceded service |
| `first_output_ms` | Yes | Subtract dispatch to get time to first output during service |
| `end_ms` | Yes | Subtract dispatch to get worker occupancy |
| `cost` | No | 1–4,096, defaults to 1. Estimate at admission, without using eventual output length |
| `deadline_ms` | No | Budget from arrival in ms, 0–86,400,000. Defaults to 0, disabling expiry |
| `status` | No | If supplied, each row must be `done` or `completed` |

Use `arrival_ms ≤ start_ms < first_output_ms ≤ end_ms`. Timing differences for service and arrival span must fit within 24 hours. If the first output and start fall in the same millisecond, obtain higher-resolution measurements before preparing the input. A missing optional column receives its default. A blank value in a present column is rejected.

The sample's second job arrives at +3, starts at +20, emits at +40 and ends at +200. Its original wait was 17 ms, its service lasted 180 ms and it took 20 ms of service to emit output. Using 197 ms as worker time would charge the historical wait again when replay schedules a new one.

- CSV uses a comma separator, UTF-8 with optional BOM, at most 256 columns and a consistent row width. Limits are 6 MiB, 1–20,000 jobs and 64 tenants.
- The file order breaks arrival ties. `req-1`, `req-2`, … follow file order, even if timestamps are unsorted.
- IDs and extra columns are discarded. Timing, order, tenant grouping and request volume remain visible. Treat the result as potentially sensitive.
- CSV uses the normal defaults of 4 workers, 96 waiting slots, quantum 8 and a 500 ms target. Use the controls or CLI options to match your situation. The comparison holds service times fixed under each counterfactual schedule.
- If the original system dropped or cancelled requests, the surviving rows are a selected subset. This replay cannot estimate how the missing population would have behaved. Do not claim the simulated hit rate describes production or GPU throughput.

## 用自己的日志回放

在[实验台](https://zfen0061-lang.github.io/queueweave-llm/?lang=zh)下载时间戳 CSV 模板，再点「导入 JSON / CSV」。把并发槽位设为 1，队列设为 4，目标设为 65 毫秒，展开高级设置把配额设为 4。在请求明细里比较三种策略如何安排 `req-2` 和 `req-3`。

填入已完成请求的租户、到达、开始执行、首次输出、结束五列。时间使用同一时钟的整数毫秒，保留模板英文表头。只有端到端耗时、没有开始执行时间的日志无法分离历史等待。第 2 个样例请求排队 17 毫秒、执行 180 毫秒。回放只保留 180 毫秒的服务时长，新策略会重新计算等待。

不提供 `cost` 时每项成本都为 1，此时无法比较成本估计优劣。`deadline_ms` 表示从到达算起的总预算，0 表示不限时。如果保留 `status` 列，值只接受 `done` 和 `completed`。输入限制为 UTF-8、6 MiB、256 列、20,000 个请求、64 个租户。可用「可重放配置」保存调好的参数和处理后的请求。

网页版在浏览器中处理，原生控制台会把选中的文件交给本机回环服务。导入会替换租户名、生成新请求编号并去掉额外列。分享前仍要检查时间、分组和流量是否敏感。若线上存在被拒绝或取消的请求，仅使用已完成样本会产生选择偏差。这里对比的是同一批样本换调度策略之后的结果。
