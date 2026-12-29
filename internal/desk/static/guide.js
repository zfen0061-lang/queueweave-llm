const timingSample=`tenant,arrival_ms,start_ms,first_output_ms,end_ms,cost,deadline_ms,status
batch,1710000000000,1710000000000,1710000000015,1710000000050,10,0,done
batch,1710000000003,1710000000020,1710000000040,1710000000200,36,0,completed
chat,1710000000005,1710000000010,1710000000014,1710000000032,3,95,done
chat,1710000000011,1710000000032,1710000000035,1710000000044,2,90,done
search,1710000000015,1710000000044,1710000000050,1710000000069,6,190,completed
`;
const demo={workers:1,queue:4,quantum:4,target_ms:65,trace:[
 {id:"A1",tenant:"batch",at_ms:0,cost:10,service_ms:50,first_ms:15,deadline_ms:0},
 {id:"A2",tenant:"batch",at_ms:3,cost:36,service_ms:180,first_ms:20,deadline_ms:0},
 {id:"C1",tenant:"chat",at_ms:5,cost:3,service_ms:22,first_ms:4,deadline_ms:95},
 {id:"C2",tenant:"chat",at_ms:11,cost:2,service_ms:12,first_ms:3,deadline_ms:90},
 {id:"S1",tenant:"search",at_ms:15,cost:6,service_ms:25,first_ms:6,deadline_ms:190}
]};
const azureCredit="Adapted from [Microsoft Azure LLM inference trace 2023](https://github.com/Azure/AzurePublicDataset/blob/77ed9f007086c68a9780a2091a1259523fef508d/AzureLLMInferenceDataset2023.md), [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). P. Patel et al., Splitwise, ISCA 2024. Excerpted timestamps and token counts. Modeled cost and service.";
function renderGuide(){
 const step=(n,title,lines,extra="")=>`<article class="box"><h2><span class="pill">0${n}</span>${title}</h2>${lines.map(p=>"<p>"+p+"</p>").join("")}${extra}</article>`;
 $("guide").innerHTML=`<div class="pagehead"><div><h1>${t("guide")}</h1><p class="sub">${tr("建议先固定输入，再逐项改变参数。","Freeze the input, then vary one parameter at a time.")}</p></div>
 <button id="back" class="btn">${t("replay")} ${icon("arrow")}</button></div><div class="chunks">`+
 step(1,tr("用一条请求解释差异","Start with one request"),[
 tr("重置后保留 Seed 17。在批处理突发场景点击时间线的色块，再点「查看详情」。比较同一条请求从到达到开始执行的等待时间。","Reset to Seed 17. Select a block in the burst trace and open Details. Compare how long that specific request waited before dispatch."),
 tr("每行 W0、W1… 对应一个并发槽。实色表示执行，斜纹表示执行途中超时。排队超时和被拒请求没有执行区间，可到「请求明细」筛选。","Each W row represents a worker. Hatching marks work cut short by expiry. Requests rejected or expired in the queue have no execution block. Find them in Requests."),
 tr("时间轴播放仅改变画面进度，指标始终覆盖整次实验。长轨迹会压缩播放。","Playback reveals the schedule. Metrics always cover the entire run. Long traces use accelerated playback.")
 ])+
 step(2,tr("三种策略怎样挑下一个请求","Which request runs next?"),[
 tr("<b>FIFO</b> 先到先服务。长批处理排在前面，交互请求可能要等很久。","<b>FIFO</b> takes the earliest arrival. A burst of long jobs can delay later interactive work."),
 tr("<b>RR</b> 每次从一个非空租户取一条任务，再轮到下一家。每个请求的耗时可能相差很大。","<b>RR</b> visits non-empty tenants in turn, one request per visit. Service times can vary widely."),
 tr("<b>DRR</b> 每轮给租户增加「配额 × 权重」的额度。够付队首成本时扣费并调度，剩余额度可累积，队列清空后归零。运行中的请求不被抢占。","<b>DRR</b> adds quantum × weight per visit. Dispatch deducts the estimated cost. Unspent credit carries forward until that queue empties. The policies never preempt running work.")
 ])+
 step(3,tr("读懂指标的分母","Read the denominators"),[
 tr("达标率 = 完成且首响应耗时 ≤ 目标的条数 ÷ 全部请求。pp 是百分点。首响应耗时从到达开始计时，包含排队。","Hit rate = completed within the first-token target / all arrivals. pp denotes percentage points. Time to first token (TTFT) includes queueing."),
 tr("P95 只基于已完成请求。将耗时升序排列，取第 ⌈0.95 × N⌉ 项。若全部失败则显示横线。超时可能发生在首次输出之后。","P95 uses only completions. Sort durations and take rank ⌈0.95 × N⌉. No completions means no P95. Some timed-out calls still emit a first token."),
 tr("峰值排队数不包含正在运行的请求。缩小队列可能让更多请求被拒，进而压低 P95。要一起看完成数与拒绝数。","Peak waiting excludes running work. A smaller queue can lower P95 by rejecting calls. Check completions and rejections together.")
 ])+
 step(4,tr("做一个能反驳自己的实验","Look for counterexamples"),[
 tr("记录突发场景中对话与批处理租户的 P95，再把 DRR 权重调到 1、1、4，检验两者能否同时受益。","Record chat and batch P95 in the burst scenario. Give batch a weight of 4 and leave the rest at 1. Can both tenants benefit?"),
 tr("换到成本低估场景。长批处理只申报 2 个成本单位，观察按估算成本分配资源的风险。用平稳流量作对照。","Switch to Underpriced work. Long batch jobs declare only 2 cost units. Compare with the steady control workload."),
 tr("换到超时压力，分别在队列上限 96 与 8 下运行。打开请求明细，检查哪类请求提前退出。","Compare queue caps 96 and 8 under Deadline pressure. Inspect which jobs exit early.")
 ])+
 step(5,tr("用自己的请求做回放","Bring a trace"),[
 tr("从实验参数区下载 CSV 模板。只填已完成的请求，使用同一个时钟记录到达、开始执行、首次输出和结束。第 2 条请求等了 17 毫秒，导入后只保留 180 毫秒执行时间。","Download the timing CSV in the settings panel. Use one clock for arrival, dispatch, first output and completion. The second job waited 17 ms. Import keeps only its 180 ms of service."),
 tr("文件名以 .csv 结尾。成本列省略时各请求按 1 计算。原 ID、提示词和其他额外列会被丢弃，租户使用别名。分享前请检查时间和业务量是否敏感。","Use a .csv file containing completed requests. Without a cost column every job costs 1. IDs and extra columns are discarded. Tenant names are replaced with aliases. Review timings and volumes before sharing."),
 tr("导入 UTF-8 JSON 数组或含 <code>trace</code> 的配置。上限 6 MiB、20,000 条、64 个租户。ID 唯一。所有时间均为整数毫秒。","Import a UTF-8 JSON array or a config with <code>trace</code>. Up to 6 MiB, 20,000 jobs and 64 tenants. Use unique IDs and integer milliseconds."),
 tr("<code>at_ms</code> 是到达时刻。<code>cost</code> 为 1–4096。<code>service_ms</code> 是占用槽位的时长。<code>first_ms</code> 从开始执行起算。<code>deadline_ms</code> 从到达起算，0 关闭。","<code>at_ms</code> is arrival time. <code>cost</code> is 1–4096. <code>service_ms</code> is worker occupancy. <code>first_ms</code> starts at dispatch. <code>deadline_ms</code> starts at arrival, 0 disables it."),
 tr("导出「可重放配置」保存输入与参数。导出的明细 CSV 是三种策略的结果表，重新导入请用配置 JSON。","Export Replay input to save all settings and jobs. The results CSV contains three separate schedules. Use the saved JSON for re-import.")
 ],`<div class="buttons"><button class="btn primary" id="tryDemo">${tr("载入 5 条示例","Load 5 jobs")}</button><button class="btn" id="saveDemo">${icon("download")}${tr("示例 JSON","Sample JSON")}</button></div>`)+
 step(6,tr("区分回放与实测","Replay and real streams"),[
 tr("实验回放由同一个 Go 引擎计算。离线页在浏览器内执行 WebAssembly，本机程序由 Go 服务计算。SHA-256 标识输入请求序列，复现还要保留参数和版本。","The same Go engine runs via WebAssembly offline or natively in the local server. SHA-256 identifies the trace. Retain settings and version as well."),
 tr("Windows 程序提供「流式实测」，以 HTTP 发送 5 个并发请求，支持单独取消。服务使用模拟 token，不需要密钥。回放参数不改变运行中的服务。","The native app adds Live streams. Run five HTTP requests and cancel one. Tokens are simulated, no credentials needed. Replay settings do not change the live server."),
 tr("源码根目录可以这样启动。实测只绑定本机。两种模式都不衡量真实模型的推理速度。","From the source root, run the following commands. The server binds to loopback. Neither mode measures GPU performance.")
 ],"<pre>go run ./cmd/study\ngo run ./cmd/streamcheck\ngo run ./cmd/queueweave serve -port 8787</pre>")+
 step(7,tr("Azure 公开轨迹怎么用","Azure trace lab"),[
 tr("从「流量场景」选择 Azure，先将并发槽位设为 12，保留队列 96。改变输出长度估计，观察分租户达标率与拒绝数。时间范围可放大，窗口内刻度相对窗口起点。","Select Azure, 12 workers and a queue cap of 96. Vary the output estimate and compare per-tenant hit rates and rejections. Zoomed ticks are relative to the selected window."),
 tr("先用 681 条历史请求估算长度，再回放后续 3,784 条。按组估计时，代码和对话分别取 13、217 个输出 token，混合估计取 183。事后对照会使用未来信息，不能当作在线方案。","Calibrate on 681 earlier requests and replay the following 3,784. The output medians for code and chat are 13 and 217 tokens. Pooling yields 183. Hindsight uses future information and cannot run online."),
 tr("设 p = 12 + ⌈输入长度 / 64⌉ 毫秒。首响应服务耗时为 p + 8，服务总时长为 p + 8 × 输出长度。这个假设不代表 Azure 的实际性能。","Define p = 12 + ⌈input length / 64⌉ ms. First output takes p + 8, service takes p + 8 × output tokens. These modeling assumptions do not measure Azure performance.")
 ,tr("「复现实验」载入之后 8 分钟的 3,921 条请求。基于前段选择的对话权重 24 不再调整。本次只要求对话达标数不低于 FIFO 并提升总达标数，未限制 P95 与拒绝数。","Replay 3,921 public arrivals loads the next 8 minutes. The selected chat weight of 24 is frozen. We require no loss of chat hits versus FIFO and a strict total hit gain. The rule has no tail latency or rejection constraint.")
 ],`<div class="buttons"><button id="guideCase" class="btn primary">${t("case")}</button></div>`)+
 step(8,tr("数据来源与再使用","Data and attribution"),[
 tr("选取代码和对话文件中相同的 18 分钟，保留请求时间及 token 数，将两种服务作为两个逻辑租户。已转为相对时间并补充模拟成本与时长。分享这组数据或衍生结果时请附上以下出处。","Two service classes act as logical tenants. An 18-minute excerpt is converted to relative arrivals and augmented with modeled service and cost. Include the following credit with derived material."),
 '<a href="https://github.com/Azure/AzurePublicDataset/blob/77ed9f007086c68a9780a2091a1259523fef508d/AzureLLMInferenceDataset2023.md" target="_blank" rel="noreferrer">Microsoft · Azure LLM inference trace 2023</a> · <a href="https://creativecommons.org/licenses/by/4.0/" target="_blank" rel="noreferrer">CC BY 4.0</a>',
 'Pratyush Patel, Esha Choukse, Chaojie Zhang, Aashaka Shah, Íñigo Goiri, Saeed Maleki, Ricardo Bianchini. <a href="https://www.microsoft.com/en-us/research/publication/splitwise-efficient-generative-llm-inference-using-phase-splitting/" target="_blank" rel="noreferrer">Splitwise: Efficient generative LLM inference using phase splitting</a>. ISCA 2024.'
 ])+"</div>";
 $("back").onclick=()=>showView("lab");
 $("guideCase").onclick=loadCase;
 $("saveDemo").onclick=()=>download("example");
 $("tryDemo").onclick=async()=>{await run(JSON.stringify(demo));showView("lab")};
}
