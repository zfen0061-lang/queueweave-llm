;(function () {
  "use strict";

  // Keep one of the browser's usual six HTTP/1.1 connections free for stats.
  const plan = [
    {tenant: "chat",   cost: 12, tokens: 24, interval_ms: 80},
    {tenant: "search", cost: 24, tokens: 30, interval_ms: 100},
    {tenant: "batch",  cost: 48, tokens: 44, interval_ms: 120},
    {tenant: "chat",   cost: 16, tokens: 32, interval_ms: 80},
    {tenant: "search", cost: 20, tokens: 26, interval_ms: 100}
  ];
  const colors = {chat: "#695de8", search: "#20af99", batch: "#ef9163"};
  const labels = {
    ready: ["待发送", "Ready"], pending: ["等待响应", "Pending"], active: ["传输中", "Streaming"],
    done: ["完成", "Done"], canceled: ["已取消", "Canceled"], timeout: ["生成超时", "Timed out"],
    queue_timeout: ["排队超时", "Queue timeout"], rejected: ["队列已满", "Queue full"],
    tenant_full: ["租户已满", "Tenant full"], shutdown: ["服务关闭", "Shutdown"], error: ["连接异常", "Stream error"]
  };
  const newRows = () => plan.map(spec => ({spec, state: "ready", count: 0}));
  let panel, english, rows = newRows(), busy = false, deadline = 24000;
  let stats, statsRequest, pollTimer;
  const t = (zh, en) => english ? en : zh;
  const byId = id => document.getElementById(id);
  const visible = () => !panel.hidden && !document.hidden;
  const ms = value => value == null ? "—" : value + " ms";
  const running = row => row.state === "pending" || row.state === "active";

  function mount() {
    const kpis = [
      t("正在执行 / 并发槽位", "Active / workers"),
      t("排队 / 队列容量", "Waiting / capacity"),
      t("累计完成 / 已接收", "Completed / admitted")
    ];
    const headers = [t("租户", "Tenant"), t("接收进度", "Tokens received"), t("状态", "State"),
      t("服务端排队", "Queue wait"), t("首 token 延迟", "First token"), t("间隔", "Interval"), t("操作", "Action")];
    panel.innerHTML = `
      <div class="pagehead">
        <div><h1>${t("流式实测", "Live streams")}</h1>
          <p class="sub">${t("同时发送 5 条请求，观察本机网关如何分配并发槽位。", "Send five requests together and watch the local gateway assign workers.")}</p>
        </div>
        <div class="actions">
          <button class="btn" id="liveStop">${t("全部取消", "Cancel all")}</button>
          <button class="btn primary" id="liveStart">
            <svg class="ico" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M6 4a1 1 0 011.5-.86l13 8a1 1 0 010 1.72l-13 8A1 1 0 016 20Z"/></svg>
            <span id="liveStartLabel"></span>
          </button>
        </div>
      </div>
      <div class="note">
        <svg class="ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M12 11v6M12 7v2"/></svg>
        ${t("计时来自真实的本机 HTTP 请求。Go 服务按固定间隔生成模拟 token，不调用模型或外部 API。下方统计覆盖本次服务启动以来的所有客户端。",
             "These are real local HTTP timings. Go generates synthetic tokens on a timer, without a model or external API. Server counters cover all clients since startup.")}
      </div>
      <div class="kpis">
        ${kpis.map((label, i) => `<div class="box kpi"><div class="kpi-label">${label}</div>
          <div class="kpi-main"><strong id="liveKpi${i}"></strong></div><div class="tiny" id="liveHint${i}"></div></div>`).join("")}
      </div>
      <div class="box liveList">
        <div class="row t-head">
          <h2>${t("本轮请求", "Current batch")}</h2>
          <label class="small">${t("单条时限", "Request deadline")}
            <select class="compact" id="liveDeadline">
              <option value="24000">${t("24 秒 · 常规", "24 s · Normal")}</option>
              <option value="1000">${t("1 秒 · 观察超时", "1 s · Force timeout")}</option>
            </select>
          </label>
        </div>
        <div class="table-wrap">
          <table aria-label="${t("本轮请求", "Current batch")}">
            <thead><tr>${headers.map(h => `<th scope="col">${h}</th>`).join("")}</tr></thead>
            <tbody>${plan.map((spec, i) => `
              <tr id="liveRow${i}">
                <td><span class="tag"><span class="swatch" style="background:${colors[spec.tenant]}"></span>${spec.tenant}
                  <span class="tiny num" id="liveID${i}"></span></span></td>
                <td><div class="ratio"><span class="track" aria-hidden="true"><b id="liveBar${i}" style="background:${colors[spec.tenant]}"></b></span>
                  <span class="num" style="min-width:7ch" id="liveCount${i}"></span></div></td>
                <td><span id="liveState${i}" class="status"></span></td>
                <td class="num" data-label="${headers[3]}" id="liveWait${i}"></td>
                <td class="num" data-label="${headers[4]}" id="liveFirst${i}"></td>
                <td class="num muted" data-label="${headers[5]}">${ms(spec.interval_ms)}</td>
                <td><button class="link" style="margin-left:auto" id="liveCancel${i}" aria-label="${t("取消请求", "Cancel request")} ${i+1} · ${spec.tenant}">${t("取消", "Cancel")}</button></td>
              </tr>`).join("")}
            </tbody>
          </table>
        </div>
        <div class="row paginator" style="flex-wrap:wrap">
          <span id="liveSummary" role="status"></span><span id="liveCounters"></span>
        </div>
      </div>
      <div class="chunks" style="margin-top:16px">
        <div class="box"><h2>${t("为什么首个 token 要等更久？", "What delays the first token?")}</h2>
          <p>${t("服务端排队只计算请求等候并发槽位的时间。首 token 延迟从浏览器发起请求开始，到解析出第一条 token 事件为止，还包括连接、首次生成和浏览器处理时间。",
            "Queue wait only counts time waiting for a worker. First-token latency runs from browser dispatch to the first parsed token event, including connection time, the first generation interval and browser processing.")}</p>
        </div>
        <div class="box"><h2>${t("试试取消和超时", "Try cancellation and timeouts")}</h2>
          <p>${t("有请求等待时，取消一条正在传输的请求，观察空出的槽位分给谁。再把时限调到 1 秒，看看排队占用了多少时间，还能收到几个 token。",
            "While another request is waiting, cancel a streaming one to see who gets the worker. Rerun with a one-second deadline to see how queue wait affects the number of tokens received.")}</p>
          <p>${t("取消会让浏览器断开连接。服务端可能已经完成，因此两端的计数偶尔会不同。",
            "Canceling disconnects the browser. The server may have finished already, so counts can differ.")}</p>
        </div>
      </div>`;

    byId("liveStart").onclick = start;
    byId("liveStop").onclick = () => rows.forEach(cancel);
    byId("liveDeadline").value = String(deadline);
    byId("liveDeadline").onchange = event => { deadline = Number(event.target.value); };
    plan.forEach((_, i) => { byId("liveCancel" + i).onclick = () => cancel(rows[i], i); });
    rows.forEach(drawRow);
    drawControls();
    drawStats();
  }

  function drawControls() {
    const remaining = rows.filter(running).length;
    const completed = rows.filter(r => r.state === "done").length;
    const ready = rows[0].state === "ready";
    byId("liveStart").disabled = byId("liveDeadline").disabled = busy;
    byId("liveStop").disabled = !remaining;
    byId("liveStartLabel").textContent = busy ? t("运行中", "Running") :
      ready ? t("发送 5 条请求", "Start 5 streams") : t("重新运行", "Run again");
    byId("liveSummary").textContent = ready ? t("3 个租户 · 5 条请求", "3 tenants · 5 requests") :
      t(`本轮完成 ${completed} / ${rows.length} · 尚未结束 ${remaining}`, `Batch done ${completed} / ${rows.length} · In flight ${remaining}`);
  }

  function drawRow(row, i) {
    const state = row.state;
    byId("liveRow" + i).dataset.state = state;
    byId("liveID" + i).textContent = row.id || "#" + (i+1);
    byId("liveCount" + i).textContent = row.count + " / " + row.spec.tokens;
    byId("liveBar" + i).style.width = (100 * row.count / row.spec.tokens) + "%";
    byId("liveFirst" + i).textContent = ms(row.first);
    byId("liveWait" + i).textContent = ms(row.wait);
    const badge = byId("liveState" + i);
    badge.textContent = t(...labels[state]);
    badge.className = "status " + (state === "queue_timeout" ? "timeout" : state === "error" ? "rejected" : state);
    byId("liveCancel" + i).disabled = !running(row);
  }

  function drawStats() {
    const s = stats;
    const values = s ? [`${s.active} / ${s.workers}`, `${s.waiting} / ${s.capacity}`, `${s.completed} / ${s.admitted}`] : [];
    const hints = s ? [
      s.closed ? t("服务关闭", "Shutdown") : t("调度策略 ", "Policy · ") + s.policy.toUpperCase(),
      s.per_tenant ? t("每租户排队上限 ", "Tenant cap · ") + s.per_tenant : t("无单租户上限", "No tenant cap"),
      t("服务启动以来", "Since startup")
    ] : [];
    if (s) {
      byId("liveCounters").textContent = t(
        `累计取消 ${s.canceled} · 超时 ${s.timed_out} · 拒绝 ${s.rejected}`,
        `Server totals · Canceled ${s.canceled} · Timed out ${s.timed_out} · Rejected ${s.rejected}`);
    } else {
      byId("liveCounters").textContent = s === null ?
        t("暂时无法读取服务统计，正在重试", "Stats unavailable, retrying") : t("读取统计中…", "Loading stats…");
    }
    for (let i = 0; i < 3; i++) {
      byId("liveKpi" + i).textContent = values[i] || "—";
      byId("liveHint" + i).textContent = hints[i] || "—";
    }
  }

  async function refresh() {
    clearTimeout(pollTimer);
    if (!visible()) {
      statsRequest?.abort();
      return;
    }
    if (statsRequest) return;
    statsRequest = new AbortController();
    const timer = setTimeout(() => statsRequest.abort(), 3000);
    try {
      const response = await fetch("/v1/stats", {cache: "no-store", signal: statsRequest.signal, redirect: "error"});
      if (!response.ok) throw Error("stats unavailable");
      stats = await response.json();
    } catch {
      stats = null;
    } finally {
      clearTimeout(timer);
      statsRequest = null;
      if (visible()) {
        drawStats();
        pollTimer = setTimeout(refresh, busy ? 450 : 3500);
      }
    }
  }

  function cancel(row, i) {
    if (!running(row)) return;
    row.state = "canceled";
    row.controller.abort();
    drawRow(row, i);
    drawControls();
  }

  // The Go gateway sends a single JSON data line per SSE event. A read may
  // contain several events or stop anywhere inside a line or UTF-8 character.
  async function readEvents(response, row, i, started) {
    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    let buffer = "";
    while (running(row)) {
      const {value, done} = await reader.read();
      if (done) throw Error("missing terminal event");
      if (!running(row)) return;
      const frames = (buffer + decoder.decode(value, {stream: true})).split(/\r?\n\r?\n/);
      buffer = frames.pop();
      for (const frame of frames) {
        const match = /^event: (\w+)\r?\ndata: (.+)$/.exec(frame);
        if (!match) throw Error("unexpected SSE frame");
        const [, name, json] = match;
        const data = JSON.parse(json);
        if (data.id !== row.id || data.tenant !== row.spec.tenant) throw Error("stream mismatch");
        if (name === "token") {
          if (data.index !== row.count + 1 || data.index > row.spec.tokens) throw Error("out-of-order token");
          if (!row.count) row.first = Math.round(performance.now() - started);
          row.count = data.index;
        } else {
          if (!["done", "timeout", "shutdown"].includes(name) || data.tokens !== row.count ||
              (name === "done" && row.count !== row.spec.tokens)) throw Error("invalid terminal event");
          row.state = name;
          return;
        }
      }
      if (visible()) drawRow(row, i);
    }
  }

  async function stream(row, i) {
    const started = performance.now();
    try {
      const response = await fetch("/v1/stream", {
        method: "POST", redirect: "error", signal: row.controller.signal,
        headers: {"Content-Type": "application/json", "Accept": "text/event-stream"},
        body: JSON.stringify({...row.spec, timeout_ms: deadline})
      });
      if (!running(row)) return;
      row.id = response.headers.get("X-QueueWeave-ID");
      if (!response.ok) {
        const {error} = await response.json();
        if (running(row)) row.state = ({queue_full: "rejected", tenant_full: "tenant_full",
          queue_timeout: "queue_timeout", shutdown: "shutdown"})[error] || "error";
        return;
      }
      row.wait = response.headers.get("X-QueueWeave-Wait-Ms");
      row.state = "active";
      drawRow(row, i);
      await readEvents(response, row, i, started);
    } catch {
      if (running(row)) {
        row.state = "error";
        row.controller.abort();
      }
    } finally {
      drawRow(row, i);
      drawControls();
    }
  }

  async function start() {
    if (busy) return;
    busy = true;
    rows = newRows();
    rows.forEach((row, i) => {
      row.controller = new AbortController();
      row.state = "pending";
      drawRow(row, i);
    });
    drawControls();
    const requests = rows.map(stream);
    refresh();
    await Promise.allSettled(requests);
    busy = false;
    drawControls();
    refresh();
  }

  // Changing the language rebuilds only the view. Streams retain their own
  // controllers, counters and start times across language and tab changes.
  window.qwLive = function (en) {
    if (!panel) {
      panel = byId("live");
      new MutationObserver(refresh).observe(panel, {attributes: true, attributeFilter: ["hidden"]});
      document.addEventListener("visibilitychange", refresh);
    }
    if (english !== !!en) {
      english = !!en;
      mount();
    } else {
      rows.forEach(drawRow);
      drawControls();
    }
    refresh();
  };
})();
