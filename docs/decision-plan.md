# Frozen policy selection rule

**Question.** Can we keep a gain in completed requests meeting a 500 ms first-token target without taking hits away from the chat class?

This is an exploratory offline exercise. We saw that equal-weight DRR traded chat hits for more code hits on the first eight minutes. That observation motivated this selection rule. The rule fixes a subsequent time block for validation. There is no random seed search.

* Use the public Azure sample with the same simulated time model and per-class cost estimator in every run. Fix 12 workers, 96 global waiting slots, no per-tenant cap and quantum 8. All comparisons start empty, drain to completion and count every arrival. Do not transfer queue state across windows.
* Learn output length medians from **18:17:04 through 18:19:04** on the CSV clock, including the start and excluding the end. Never refit these medians.
* Use **18:19:04 through 18:27:04** for selection. Keep code weight at 1. Evaluate FIFO plus DRR with integer chat weights 1, 2, 3, 4, 6, 8, 12, 16 and 24.
* Select among candidates with chat hits at least equal to FIFO on the selection window. Maximize overall hits. Break ties by fewer rejections, then prefer FIFO, then the smaller weight. A weight of zero denotes the feasible FIFO fallback. Compare integer counts since the inputs and denominators are identical.
* Freeze the choice. Evaluate **18:27:04 through 18:35:04** once as a later check. Compare only FIFO, equal-weight DRR and the selected configuration. Do not retune after observing this block.
* Report both per-class hit counts, all-arrival hit rate, rejection count and completed-only first-token p95. Mark the check successful only for a non-FIFO choice that strictly increases total hits while matching or exceeding FIFO chat hits. Report a failed check as a failed check. The rule does not constrain tail latency or rejection count, so report both even when the constraint holds.

Slicing a single trace into adjacent blocks does not give independent replications. The class labels are proxies. Even a successful check would provide no guarantee for other workloads, hardware or models. See [data and modeling notes](azure.md).
