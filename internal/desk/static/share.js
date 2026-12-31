// A built-in preset can be shared without its rows. Imported JSON can name
// a built-in scenario and include private weight keys, so provenance matters.
// Trust starts only at defaults(), and follows successful reruns and restores.
const publicConfigs=new WeakSet();
const publicLab="https://zfen0061-lang.github.io/queueweave-llm/";
const linkPresets=["burst","steady","deadline","skew","azure","azure-pooled","azure-oracle","azure-later"];
const weightKeys=s=>s.startsWith("azure")?["chat","code"]:["chat","search","batch"];

// The fragment has an allowlist in both directions. Never copy the address
// bar, file path, referrer, request filters, trace or arbitrary tenant keys.
function replayLink(){
 const c=book.config;
 if(!publicConfigs.has(c)||!linkPresets.includes(c.scenario))return "";
 const base=defaults(),parts=new URLSearchParams({replay:c.scenario,lang:english?"en":"zh"});
 if(policy==="rr")parts.set("policy","rr");
 for(const k of Object.keys(knobs))if(c[k]!==base[k])parts.set(k,String(c[k]));
 const weights=c.weights||{},allowed=weightKeys(c.scenario);
 if(Object.keys(weights).some(k=>!allowed.includes(k)))return "";
 for(const k of allowed)if(Object.hasOwn(weights,k))parts.set(k,String(weights[k]));
 return publicLab+"#"+parts;
}
function readReplay(hash){
 if(hash.length>384)return null;
 const parts=new URLSearchParams(hash.slice(1)),scenario=parts.get("replay");
 if(!linkPresets.includes(scenario))return null;
 const seen=new Set(),c=defaults({scenario});
 const lang=parts.get("lang")??"zh",p=parts.get("policy")??"drr";
 if(!["en","zh"].includes(lang)||!["drr","rr"].includes(p))return null;
 for(const [key,value] of parts){
  if(seen.has(key))return null;
  seen.add(key);
  if(["replay","lang","policy"].includes(key))continue;
  if(!/^(0|[1-9]\d{0,9})$/.test(value))return null;
  const n=Number(value);
  if(weightKeys(scenario).includes(key)){
   if(n<1||n>64)return null;
   c.weights[key]=n;
  }else if(Object.hasOwn(knobs,key)){
   const [min,,,max]=knobs[key];
   if(n<(key==="target_ms"?1:min)||n>max)return null;
   c[key]=n;
  }else return null;
 }
 return {c,lang,p};
}
// Only tabs opened with a valid replay fragment follow edited controls. A
// normal visit does not record any settings in the address bar. Drop a
// previous preset fragment as soon as an imported replay replaces it.
function syncSharedTab(){
 if(!location.hash.startsWith("#replay=")||!readReplay(location.hash))return;
 const link=replayLink(),hash=link?new URL(link).hash:"";
 if(location.hash===hash)return;
 try{
  const url=new URL(location.href);
  url.hash=hash;
  history.replaceState(history.state,"",url);
 }catch{
  // A file viewer may limit history access. Share always constructs a fresh link.
 }
}
async function openReplay(initial=false){
 const hash=location.hash;
 if(!hash.startsWith("#replay=")){
  if(initial){cfg=defaults();await run(undefined,true)}
  return;
 }
 const shared=readReplay(hash);
 if(!shared){
  if(initial){cfg=defaults();await run(undefined,true)}
  if(location.hash===hash)reportError("实验链接无效，未应用链接参数。 · Invalid replay link. No link settings applied.");
  return;
 }
 $("detail").close();
 english=shared.lang==="en";policy=shared.p;
 cfg=shared.c;view="lab";logPolicy(policy);resetFilters();
 $("advanced").open=window.innerWidth>930&&(Object.keys(cfg.weights).length>0||cfg.quantum!==8||cfg.per_tenant!==0);
 await run(undefined,true);
 if(!initial)window.scrollTo(0,0);
}
function resultText(){
 const c=book.config,a=active(),b=active("fifo"),x=a.overall,y=b.overall;
 const chat=r=>r.tenants.find(z=>z.name==="chat")?.slo_hits;
 const chatWeight=c.weights?.chat??1;
 const weight=policy==="drr"?tr(`（对话权重 ${chatWeight}）`,` (chat weight ${chatWeight})`):"";
 const p=policy.toUpperCase()+weight;
 return tr(
  `QueueWeave · ${t(c.scenario)}，${fmt(x.total)} 条请求，模拟服务时长，${c.workers} 个并发槽位。\n${p} 与 FIFO 对比，${ms(c.target_ms)} 内首响应且完成 ${fmt(x.slo_hits)} 对 ${fmt(y.slo_hits)} 条，其中对话 ${fmt(chat(a))} 对 ${fmt(chat(b))} 条。拒绝 ${fmt(x.rejected)} 对 ${fmt(y.rejected)} 条。完成请求的首响应 P95 为 ${ms(x.first_p95_ms)} 对 ${ms(y.first_p95_ms)}。`,
  `QueueWeave · ${t(c.scenario)}. ${fmt(x.total)} arrivals, simulated service, ${c.workers} workers.\n${p} vs FIFO. ${fmt(x.slo_hits)} vs ${fmt(y.slo_hits)} completions with a first token within ${ms(c.target_ms)}, including ${fmt(chat(a))} vs ${fmt(chat(b))} chat hits. ${fmt(x.rejected)} vs ${fmt(y.rejected)} rejected. First-token p95 for completions was ${ms(x.first_p95_ms)} vs ${ms(y.first_p95_ms)}.`);
}
function closeShare(){
 $("shareDialog").close();
 $("shareText").value="";
 $("copyStatus").textContent="";
}
function showShare(){
 const link=replayLink();
 $("shareContent").hidden=!link;
 $("privateNote").hidden=!!link;
 $("shareText").value=link?resultText()+"\n\n"+link:"";
 $("closeShare").ariaLabel=tr("关闭","Close");
 $("copyStatus").textContent="";
 $("shareDialog").showModal();
}
async function copyShare(linkOnly){
 const field=$("shareText"),text=field.value,dialog=$("shareDialog");
 if(!dialog.open||!text)return;
 const start=linkOnly?text.lastIndexOf("\n")+1:0;
 try{
  await navigator.clipboard.writeText(text.slice(start));
  if(dialog.open&&text===field.value)$("copyStatus").textContent=linkOnly?tr("已复制链接。","Link copied."):tr("已复制结果和链接。","Result and link copied.");
 }catch{
  if(!dialog.open||text!==field.value)return;
  field.focus();field.setSelectionRange(start,text.length);
  field.scrollTop=linkOnly?field.scrollHeight:0;
  $("copyStatus").textContent=tr("已选中内容，请用系统复制功能。","Text selected. Use your device’s Copy command.");
 }
}
function wireShare(){
 $("share").onclick=showShare;
 $("closeShare").onclick=closeShare;
 $("shareDialog").onclick=e=>{if(e.target===$("shareDialog"))closeShare()};
 $("copyLink").onclick=()=>copyShare(true);
 $("copyResult").onclick=()=>copyShare(false);
 window.addEventListener("hashchange",()=>openReplay());
}
