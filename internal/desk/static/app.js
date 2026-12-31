// Shared state and controls. The simulation itself always runs in Go.
const $ = id => document.getElementById(id);
const each = (selector, fn) => document.querySelectorAll(selector).forEach(fn);
const offline = typeof window.qwWasm === "string";
let english = false, book, cfg, view = "lab", policy = "drr", selected = 0, workerPage = 0;
let tick = 0, notifyTimer, pending, requestNo = 0;
const maxBytes = 6*1024*1024;
const fmt = n => n==null ? "—" : n.toLocaleString("en-US");
const ms = n => n==null ? "—" : fmt(n)+" ms";
const tr = (cn,en) => english ? en : cn;
const esc = x => String(x).replace(/[&<>"']/g, c=>({"&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;","'":"&#39;"}[c]));
const texts = {
 replay:["实验回放","Replay"],requests:["请求明细","Requests"],guide:["实验手册","Field guide"],live:["流式实测","Live streams"],
 title:["调度策略对比","Scheduling lab"], subtitle:["同一组请求，比较不同调度策略下的响应时间与资源分配。","Replay the same arrivals under different scheduling policies."],
 import:["导入 JSON / CSV","Import JSON / CSV"],csvTemplate:["下载时间戳 CSV 模板","Download timing CSV"],export:["导出实验","Export"],input:["可重放配置 · JSON","Replay input · JSON"],full:["完整结果 · JSON","Full results · JSON"],csv:["请求明细 · CSV","Request log · CSV"],md:["实验简报 · Markdown","Summary · Markdown"],
 settings:["实验设置","Configuration"],reset:["重置","Reset"],scenario:["流量场景","Workload"],advanced:["高级设置","Advanced"],virtual:["回放按虚拟时钟计算，服务时长为模拟值。","Virtual clock with simulated service times."],
 azure:["Azure · 公开请求","Azure · Public trace"],"azure-pooled":["Azure · 全局估计","Azure · Pooled"],"azure-oracle":["Azure · 事后对照","Azure · Hindsight"],
 azureDesc:["公开到达时间与长度，模拟服务时长。前 2 分钟校准，后 8 分钟回放。","Public arrivals and lengths, modeled service. 2 min for calibration, 8 for replay."],
 oracleDesc:["使用事后才知道的输出长度估计成本，只作对照。时长仍为模拟值。","Uses future output sizes for cost as a diagnostic only. Service is simulated."],
 "azure-later":["Azure · 后续验证","Azure · Validation"],
 "azure-laterDesc":["后续 8 分钟，使用早期校准的分组成本。到达时间公开，服务时长为模拟值。","Next 8 min. Public arrivals, historical estimates and simulated service."],
 case:["复现实验 · 3,921 条公开请求","Replay 3,921 public arrivals"],
 share:["分享","Share"],shareTitle:["分享实验回放","Share a replay"],
 shareHint:["链接只含内置场景、语言、策略和数值设置。打开后在对方浏览器中重新计算。","The link contains only a preset, language, policy and numeric settings. Opening it reruns the experiment in the reader’s browser."],
 privateNote:["导入的文件和沿用其设置的实验不会生成链接。点「重置」或重新载入 3,921 条公开请求，即可分享内置实验。","Links are off for imports and any settings carried over from them. Reset or replay the 3,921 public arrivals to share a built-in experiment."],
 copyLink:["仅复制链接","Copy link"],copyResult:["复制结果和链接","Copy result and link"],
 source:["在 GitHub 查看源码","View source on GitHub"],
 baseline:["FIFO 先到先服务","FIFO · First in, first out"],timeline:["执行时间线","Execution timeline"],tenants:["各租户表现","Tenant breakdown"],allRequests:["查看请求","Inspect requests"],clear:["清除","Clear"],
 burst:["批处理突发","Batch burst"],steady:["平稳流量","Steady flow"],deadline:["超时压力","Deadline pressure"],skew:["成本低估","Underpriced work"],custom:["导入的数据","Imported trace"],
 burstDesc:["长任务集中到达，随后是对话与检索。","A wave of long jobs precedes chat and search requests."],
 steadyDesc:["到达相对均匀，观察队列空闲时的差异。","Even arrivals with spare capacity. A control condition."],
 deadlineDesc:["三波请求有不同的时限，排队也消耗时间。","Three waves with deadlines that include queueing time."],
 skewDesc:["批处理成本被刻意低估，观察调度偏差。","Batch costs are deliberately underestimated."],
 customDesc:["按导入的相对时间与成本逐条回放。","Playing the supplied arrival times and cost estimates."],
 workers:["并发槽位","Workers"],queue:["队列上限","Queue cap"],target_ms:["首响应目标","SLO target"],per_tenant:["租户排队上限","Tenant cap"],quantum:["每轮配额","DRR quantum"],seed:["随机种子","Seed"],
 rr:["RR 租户轮询","RR · Round robin"],drr:["DRR 按成本轮询","DRR · Deficit round robin"],fifo:["FIFO 先到先服务","FIFO · First in, first out"],
 tenant:["租户","Tenant"],done:["完成","Done"],timeout:["超时","Timeout"],rejected:["队列已满","Queue full"],tenant_full:["租户限额","Tenant full"],
 slo:["首响应达标率","SLO hit rate"],p95:["首响应 P95","P95 first token"],peak:["峰值排队数","Peak waiting"],complete:["完成","Completed"],drop:["超时 / 拒绝","Timeout / rejected"],
 id:["请求 ID","Request ID"],cost:["预估成本","Cost"],arrival:["到达","Arrival"],start:["开始","Start"],end:["结束","End"],status:["状态","Status"],wait:["排队","Wait"],first:["首响应耗时","First token"],total:["请求总数","Requests"],
};
const t = key => texts[key] ? texts[key][english?1:0] : key;
const paths = {
 link:"M10 13a5 5 0 0 0 7.5.5l3-3a5 5 0 0 0-7-7l-1.8 1.8M14 11a5 5 0 0 0-7.5-.5l-3 3a5 5 0 0 0 7 7l1.8-1.8",
 lab:"M3 4h18v16H3z M7 9h5m3 0h3M7 15h2m3 0h6",list:"M8 6h13M8 12h13M8 18h13M3 6h.2M3 12h.2M3 18h.2",
 book:"M12 6c-3-2-6-2-10-2v14c4 0 7 0 10 2 3-2 6-2 10-2V4c-4 0-7 0-10 2v14",pulse:"M2 12h5l3-9 4 18 3-9h5",
 arrow:"M4 12h16m-6-6 6 6-6 6",down:"m6 9 6 6 6-6",right:"m9 6 6 6-6 6",left:"m15 6-6 6 6 6",
 upload:"M12 16V3m-5 5 5-5 5 5M4 15v5h16v-5",download:"M12 3v13m-5-5 5 5 5-5M4 15v5h16v-5",
 reset:"M3 5v6h6M3 11a9 9 0 1 1 2 7",info:"M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0M12 11v5M12 7.5v.1",
 shuffle:"M3 6h3c5 0 6 12 11 12h4l-3-3m0 6 3-3M3 18h3q2 0 3-2M15 7q1-1 3-1h3l-3-3m0 6 3-3",
 tune:"M3 6h3m4 0h11M3 12h11m4 0h3M3 18h5m4 0h9M6 4h4v4H6zM14 10h4v4h-4zM8 16h4v4H8z",
 file:"M5 3h9l5 5v13H5zM14 3v6h5M9 13h6M9 17h5",repeat:"M3 11V8a3 3 0 0 1 3-3h14l-3-3m0 6 3-3M21 13v3a3 3 0 0 1-3 3H4l3 3m0-6-3 3",
 find:"M17 10a7 7 0 1 1-14 0 7 7 0 0 1 14 0m-2 5 6 6",play:"M7 4l13 8L7 20z",pause:"M7 5h3v14H7zM15 5h3v14h-3z",
 close:"M5 5l14 14M19 5 5 19",up:"M12 20V4m-7 7 7-7 7 7",lower:"M12 4v16m-7-7 7 7 7-7",
};
function icon(name){
 return `<svg class="ico" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" fill="${name==="play"||name==="pause"?"currentColor":"none"}" aria-hidden="true"><path d="${paths[name]||""}"/></svg>`;
}
const palette=["#9e63ca","#4d89d3","#dd6c94","#b69536","#3398a8","#748453","#727ba6"];
let colors = new Map();
function color(name){return colors.get(name)||"#7182ab"}
const nameOf = name=>name==="batch"?tr("批处理","Batch"):name==="chat"?tr("对话","Chat"):name==="search"?tr("检索","Search"):name==="code"?tr("代码","Code"):name;
function swatch(name){return `<span class="swatch" style="background:${color(name)}"></span>`}
function tag(name){return `<span class="tag" title="${esc(name)}">${swatch(name)}<span class="cut">${esc(nameOf(name))}</span></span>`}
function active(p=policy){return book.runs.find(r=>r.policy===p)}
function names(){return book.runs[0].tenants.map(g=>g.name)}
function focusNames(){return ["chat","search","batch"].filter(k=>names().includes(k)).concat(names().filter(k=>!["chat","search","batch"].includes(k)))}
function defaults(changes={}){
 const c={scenario:"burst",seed:17,workers:4,queue:96,per_tenant:0,quantum:8,target_ms:500,weights:{},...changes};
 publicConfigs.add(c);
 return c;
}
function restoreConfig(){
 cfg={...book.config,weights:{...book.config.weights}};
 if(cfg.scenario==="custom")cfg.trace=book.trace;
 if(publicConfigs.has(book.config))publicConfigs.add(cfg);
}
function stopError(){ $("error").hidden=true }
function reportError(s){$("error").textContent=s;$("error").hidden=false;window.scrollTo(0,0)}
function notify(s){clearTimeout(notifyTimer);$("toast").textContent=s;$("toast").hidden=false;notifyTimer=setTimeout(()=>$("toast").hidden=true,2800)}
function rangeFill(node){node.style.setProperty("--progress",((+node.value-node.min)/(node.max-node.min)*100)+"%")}
const knobs={
 workers:[1,16,1,128],queue:[1,192,1,100000],target_ms:[25,2000,25,86400000],
 per_tenant:[0,128,1,100000],quantum:[1,64,1,4096],seed:[0,0,1,2147483647]
};
function field(key){
 const [min,top,step,maximum]=knobs[key],extra=key==="target_ms"?"ms":key==="per_tenant"?tr("0 关闭","0 off"):"";
 const floor=key==="target_ms"?1:min;
 return `<div class="field"><div class="row"><label for="n-${key}">${t(key)} <span class="suffix">${extra}</span></label><input type="number" id="n-${key}" inputmode="numeric" min="${floor}" max="${maximum}" value="${cfg[key]}" data-option="${key}"></div>${top?`<input type="range" id="r-${key}" aria-label="${t(key)}" data-option="${key}" min="${min}" max="${top}" step="${step}" value="${cfg[key]}">`:""}</div>`;
}
function controls(){
 const presets=["burst","steady","deadline","skew","azure","azure-later"];
 const azure=cfg.scenario.startsWith("azure")&&cfg.scenario!=="azure-later",fixed=azure||cfg.scenario==="custom"||cfg.scenario==="azure-later";
 if(cfg.scenario==="custom")presets.push("custom");
 $("scenario").innerHTML=presets.map(s=>`<option value="${s}">${t(s)}</option>`).join("");
 $("scenario").value=azure?"azure":cfg.scenario;
 $("estimates").hidden=!azure;
 if(azure){
  $("estLabel").textContent=tr("输出长度估计","Output length estimate");
  $("estimate").innerHTML=["azure","azure-pooled","azure-oracle"].map((v,i)=>`<option value="${v}">${[tr("按租户估计","Tenant median"),tr("混合估计","Pooled median"),tr("已知真实长度 · 仅对照","Hindsight · diagnostic")][i]}</option>`).join("");
  $("estimate").value=cfg.scenario;
 }
 $("params").innerHTML=["workers","queue","target_ms"].map(field).join("");
 $("extra").innerHTML=["quantum","per_tenant",...(fixed?[]:["seed"])].map(field).join("");
 each("input[data-option]",node=>{
  const key=node.dataset.option,range=node.type==="range";
  if(range)syncSlider(node,cfg[key]);
  function update(){
   if(!node.checkValidity()||node.value===""){node.value=cfg[key];return}
   cfg[key]=node.valueAsNumber;
   if(range){
    $("n-"+key).value=cfg[key];rangeFill(node);
   }else if($("r-"+key)){
    syncSlider($("r-"+key),cfg[key]);
   }
   schedule();
  }
  node.addEventListener(range?"input":"change",update);
  if(!range)node.addEventListener("keydown",ev=>{if(ev.key==="Enter")node.blur()});
 });
 $("shuffle").hidden=fixed;
 $("shuffle").title=tr("换一个随机种子","Use another seed");
}
function syncSlider(r,value){
 const [lo,hi,step]=knobs[r.dataset.option];
 r.min=Math.min(lo,value);r.max=Math.max(hi,value);
 r.step=(value-lo)%step!==0?1:step;
 r.value=value;rangeFill(r);
}
function weightControls(){
 const ns=focusNames();
 $("weights").innerHTML=`<label>${tr("DRR 租户权重","DRR weights")}</label>`+ns.map((n,i)=>
  `<div class="weight"><label for="w${i}" title="${esc(n)}">${swatch(n)} ${esc(nameOf(n))}</label><input id="w${i}" type="number" min="1" max="64" data-weight="${i}" value="${Object.hasOwn(cfg.weights||{},n)?cfg.weights[n]:1}"></div>`
 ).join("");
 each("[data-weight]",node=>node.onchange=()=>{
  const name=ns[+node.dataset.weight];
  if(!node.checkValidity()||node.value===""){weightControls();return}
  cfg.weights={...cfg.weights,[name]:node.valueAsNumber};
  schedule();
 });
}
function localize(){
 document.documentElement.lang=english?"en":"zh-CN";
 document.title="QueueWeave · "+t("title");
 each("[data-t]",el=>el.textContent=t(el.dataset.t));
 $("lang").textContent=tr("EN","中文");
 $("lang").ariaLabel=tr("English","简体中文");
 $("mode").textContent=offline?tr("离线 · WASM","Offline · WASM"):tr("本机 · Go","Local · Go");
 $("scrub").ariaLabel=tr("虚拟时间","Virtual clock");
 $("chart").ariaLabel=tr("两组并发槽位。左右方向键选择请求，回车打开详情。","Two worker timelines. Select a request with the arrow keys and press Enter for details.");
 $("prev").ariaLabel=tr("上一页","Previous");
 $("next").ariaLabel=tr("下一页","Next");
 $("logTenant").ariaLabel=t("tenant");$("logStatus").ariaLabel=t("status");
 $("search").placeholder=tr("搜索请求 ID 或租户","Search by request ID or tenant");
 $("search").ariaLabel=$("search").placeholder;
 $("foot").textContent="QueueWeave  /  v"+book.version+"   ·   "+tr("本机处理，无外部请求","Local computation, no external calls");
 controls();renderStudy();renderFilters();renderGuide();showView(view,false);
}
function showView(v,scroll=true){
 if(v==="live"&&offline)v="lab";
 $("toast").hidden=true;
 $("digest").hidden=v!=="lab"&&v!=="log";
 view=v;pause();
 ["lab","log","live","guide"].forEach(x=>$(x).hidden=x!==v);
 each("[data-nav]",el=>{el.classList.toggle("selected",el.dataset.nav===v);if(el.dataset.nav===v)el.setAttribute("aria-current","page");else el.removeAttribute("aria-current")});
 if(v==="lab")draw();
 if(v==="log")renderLog();
 if(v==="live"&&window.qwLive)window.qwLive(english);
 $("exports").hidden=true;$("export").setAttribute("aria-expanded","false");
 if(scroll)window.scrollTo({top:0});
}
async function engine(src,csv){
 if(offline)return JSON.parse(csv?window.queueWeaveReplay(src,"csv"):window.queueWeaveReplay(src));
 const response=await fetch("/api/replay",{method:"POST",headers:{"Content-Type":csv?"text/csv":"application/json"},body:src});
 return await response.json();
}
// The controls can lead the latest completed report by a debounce interval
// and an HTTP round trip. Do not export the previous experiment during it.
function computing(active){
 $("export").disabled=active||!book;
 $("share").disabled=$("swapWeight").disabled=active||!book;
 if(active)closeShare();
 $("export").setAttribute("aria-busy",String(active));
 each("[data-dl]:not([data-dl=timings])",b=>b.disabled=active||!book);
 if(active){$("exports").hidden=true;$("export").setAttribute("aria-expanded","false")}
}
function schedule(){
 requestNo++;
 computing(true);
 clearTimeout(pending);
 pending=setTimeout(()=>run(),65);
}
async function run(customText,initial=false,csv=false){
 clearTimeout(pending);
 const n=++requestNo;
 computing(true);
 pause();
 const trusted=customText===undefined&&publicConfigs.has(cfg);
 const src=customText??JSON.stringify(cfg);
 try{
  const data=await engine(src,csv);
  if(n!==requestNo)return;
  if(data.error)throw Error(data.error);
  const old=book;
  const newTrace=!old||data.trace_sha256!==old.trace_sha256;
  book=data;
  if(trusted)publicConfigs.add(data.config);
  restoreConfig();
  if(newTrace){selected=data.trace.findIndex(r=>r.tenant==="chat");if(selected<0)selected=0}
  workerPage=0;
  fraction=1;
  zoom=1;offset=0;
  colors=new Map([["chat","#695de8"],["search","#20af99"],["batch","#ef9163"],["code","#3488d9"]]);
  names().forEach((name,i)=>{if(!colors.has(name))colors.set(name,palette[i%palette.length])});
  stopError();
  $("startup").hidden=true;
  if(initial){localize();return}
  if(customText!==undefined)controls();
  if(newTrace)resetFilters();
  renderStudy();renderFilters();
  if(view==="log")renderLog();
  if(customText!==undefined)notify(tr("已载入 ","Loaded ")+data.trace.length+tr(" 条请求"," requests")+(csv?tr(" · 已替换租户名并扣除原排队时间"," · Tenant aliases, original wait removed"):""));
 }catch(e){
  if(n!==requestNo)return;
  $("startup").hidden=true;
  if(book){restoreConfig();controls();weightControls()}
  reportError(tr("无法运行实验 · ","Experiment failed · ")+e.message);
 }finally{
  if(n===requestNo)computing(false);
 }
}
function wire(){
 each("[data-i]",el=>el.innerHTML=icon(el.dataset.i));
 if(!offline)document.querySelector('[data-nav="live"]').hidden=false;
 each("[data-nav]",el=>el.onclick=()=>{if(book)showView(el.dataset.nav)});
 each("[data-go]",el=>el.onclick=()=>{if(el.dataset.go==="log"){logPolicy(policy);resetFilters()}showView(el.dataset.go)});
 $("lang").onclick=()=>{if(book){english=!english;localize()}};
 $("scenario").onchange=()=>{
  cfg.scenario=$("scenario").value;delete cfg.trace;cfg.weights={};
  controls();run();
 };
 $("estimate").onchange=()=>{cfg.scenario=$("estimate").value;run()};
 $("loadCase").onclick=loadCase;
 $("swapWeight").onclick=()=>{
  cfg.weights.chat=(book.config.weights?.chat??1)===24?1:24;
  run();
 };
 $("shuffle").onclick=()=>{cfg.seed=(cfg.seed+1)%2147483648;controls();run()};
 $("reset").onclick=()=>{policy="drr";cfg=defaults();resetFilters();logPolicy("drr");$("advanced").open=false;controls();run()};
 each("[data-p]",b=>b.onclick=()=>{policy=b.dataset.p;renderStudy()});
 $("import").onclick=()=>$("file").click();
 $("file").onchange=async e=>{
  const file=e.target.files[0];e.target.value="";if(!file)return;
  if(file.size>maxBytes){reportError(tr("文件超过 6 MiB","File exceeds 6 MiB"));return}
  clearTimeout(pending);
  const id=++requestNo;
  computing(true);
  try{
   const raw=new TextDecoder("utf-8",{fatal:true}).decode(await file.arrayBuffer());
   if(id===requestNo)await run(raw,false,/\.csv$/i.test(file.name));
  }catch(err){
   if(id===requestNo){
    restoreConfig();
    controls();weightControls();computing(false);reportError(err.message);
   }
  }
 };
 $("export").onclick=()=>{
  const menu=$("exports");menu.hidden=!menu.hidden;
  $("export").setAttribute("aria-expanded",String(!menu.hidden));
 };
 function hideMenu(){$("exports").hidden=true;$("export").setAttribute("aria-expanded","false")}
 document.addEventListener("click",e=>{if(!e.target.closest(".menu-anchor"))hideMenu()});
 document.addEventListener("keydown",e=>{if(e.key==="Escape")hideMenu()});
 each("[data-dl]",b=>b.onclick=()=>{hideMenu();download(b.dataset.dl)});
 wirePlot();wireLog();wireShare();
}
function loadCase(){
 policy="drr";logPolicy(policy);resetFilters();
 cfg=defaults({scenario:"azure-later",workers:12,weights:{chat:24,code:1}});
 controls();$("advanced").open=window.innerWidth>930;run();showView("lab");
}
async function boot(){
 try{
  if(offline){
   const go=new Go();
   const bytes=Uint8Array.from(atob(window.qwWasm),x=>x.charCodeAt(0));delete window.qwWasm;
   const loaded=await WebAssembly.instantiate(bytes,go.importObject);
   go.run(loaded.instance).catch(e=>reportError(e.message));
  }
  wire();await openReplay(true);
 }catch(e){$("startup").hidden=true;reportError("QueueWeave · "+e.message)}
}
window.addEventListener("DOMContentLoaded",boot);
