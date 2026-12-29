# 通过回归测试理解过期与重新入队

从短轨迹手算开始，复现过期任务的排队问题。最后检查不同服务目标如何改变调度选择。

## 第一轮 · 只用浏览器，先预测再运行

打开实验手册，点击「载入 5 条示例」。先不看详情，在纸上画出 FIFO 的顺序。只有一个槽位，A1 从 0 到 50 ms，A2 在 3 ms 已到达，C1 在 5 ms 到达、总预算 95 ms。想一想 C1 在什么时刻退出，是否能开始服务，以及 C2 和 S1 是否也能等到。

<details><summary>核对推演</summary>

FIFO 在 50 ms 选 A2，直到 230 ms 才释放。C1 在 100 ms、C2 在 101 ms、S1 在 205 ms 已过期。三条请求都没有开始服务。切到 DRR 查看顺序，解释为什么成本很高的 A2 不能在每次访问中立即拿到足够额度。最后改变 A2 成本，保持服务时长 180 ms，检查分配会怎样变化。

</details>

## 第二轮 · 复现一次真实出现过的回归

场景只有三个角色。一个长任务占满唯一槽位。租户 A 先排队并过期，租户 B 仍在等。此时 A 又来一条新请求。新 A 应当排在 B 后面。当清理只在队列满时触发，旧 A 可能还占着原来的队首位置。

源码提供了独立练习生成器。需要 Python 3.10+ 和 Go 1.23+。在源码根目录运行，练习目录必须是尚不存在的兄弟目录。命令只复制调度和网关包，不会修改原项目。

```sh
python tests/regression_lab.py --exercise ../queueweave-practice
cd ../queueweave-practice
go test ./internal/gateway -run TestExpiredLaneCannotPassEarlierTenantOnReentry -count=1 -v
```

**先留下一次失败输出。** 找到触发条件后再写产生问题的事件顺序。修改实现，让已有断言通过。不要删测试或放宽条件。尝试新增一个租户上限先于全局上限触发的用例。用下列命令验证。

```sh
go test ./...
go test ./internal/gateway -run 'TestExpired|TestCanceled' -count=10
go test -race ./...
```

竞态检测要求启用 cgo 并有受支持的 C 编译器。没有编译器时仍可先做普通测试。想单独重放一次失败与修复对照，在原始项目根目录执行 `python tests/regression_lab.py`。它在临时副本引入同一缺陷，确认出现预期失败，再验证原项目。

<details><summary>完成后核对关键实现</summary>

从 [Gateway.admit](../internal/gateway/pool.go) 进入。入队前先用最早待处理截止时间的下界判断是否需要清理。过期任务移除后，空租户退出活跃链表。A 再次出现时只能加入队尾。下界过旧最多会提前触发额外的扫描。常规取消可按 ID 定位，时间触发的清理有线性扫描成本。读 [TestExpiredLaneCannotPassEarlierTenantOnReentry](../internal/gateway/pool_test.go) 和 [TestEligibleOrderMatchesExplicitRemoval](../internal/sched/model_test.go) 解释为什么两者覆盖的问题不同。

</details>

## 第三轮 · 给现有目标加一道真实约束

现有规则保证对话达标数，同时追求总达标数。现在增加一条「拒绝数不能高于 FIFO」。先手算[候选表](../evidence/decision.txt)，再给 [choose](../cmd/study/decision.go) 写一个单独的对照函数和测试。保留原规则和结果，避免改写实验历史。

- 从选择窗口能选出什么。若没有符合条件的 DRR，应该回到哪个方案。
- 是否应该同时保护代码类达标数。哪些约束可能互相冲突。
- 新规则已经受到后续结果的启发，不能在同一窗口声称重新获得独立验证。请先写下下一段数据的时间界限、指标和失败条件，再做检验。
