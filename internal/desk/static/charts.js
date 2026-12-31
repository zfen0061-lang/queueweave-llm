// Compare outcomes on a common, fixed trace. All durations come from Go.
const score = m=>100*m.slo_hits/m.total;
const percent = m=>score(m).toFixed(1)+"%";
const firstDelay = r=> r.first_at_ms<0?null:r.first_at_ms-r.at_ms;
const queueDelay = r=> r.start_ms>=0?r.start_ms-r.at_ms:r.status==="timeout"?r.end_ms-r.at_ms:null;
function deltaClass(a,b,more=false){
 if(a==null||b==null||a===b)return "";
 return (a>b)===more?"good":"bad";
}
function kpi(label,a,b,unit="",pct=false){
 const v=x=>x==null?"—":pct?x.toFixed(1)+"%":fmt(x);
 const diff=a==null||b==null?null:a-b;
 let delta="";
 if(diff!=null){
  const abs=Math.abs(diff);
  delta=abs===0?tr("持平","No change"):icon(diff>0?"up":"lower")+
   (pct?(abs<0.05?"<0.1":abs.toFixed(1))+" pp":fmt(abs)+(unit?" "+unit:""));
 }
 return `<div class="box kpi"><div class="kpi-label">${label}</div>
 <div class="kpi-main"><strong>${v(a)}${unit&&a!=null?`<small>${unit}</small>`:""}</strong>
 ${delta?`<span class="pill ${deltaClass(a,b,pct)}">${delta}</span>`:""}</div>
 <div class="tiny">FIFO &nbsp; ${v(b)} ${b==null?"":unit}</div></div>`;
}
function histogram(){
 const bins=Array.from({length:24},()=>new Map()),totals=Array(24).fill(0);
 const end=book.trace.reduce((x,r)=>Math.max(x,r.at_ms+1),1);
 for(const r of book.trace){
  const k=Math.floor(24*r.at_ms/end),m=bins[k];
  m.set(r.tenant,(m.get(r.tenant)||0)+1);
  totals[k]++;
 }
 const scale=51/Math.max(...totals);
 let data="";
 bins.forEach((b,i)=>{
  if(!totals[i])return;
  let y=54;
  const start=Math.ceil(i*end/24),finish=Math.ceil((i+1)*end/24)-1;
  data+=`<g><title>${start}–${finish} ms · ${totals[i]}</title>`;
  b.forEach((n,name)=>{
   y-=n*scale;
   data+=`<rect x="${i*10+1}" width="7.8" y="${y}" height="${n*scale}" rx="1.3" fill="${color(name)}"/>`;
  });
  data+="</g>";
 });
 const title=tr("随时间到达的请求数","Requests by arrival time");
 $("arrivals").innerHTML=`<svg viewBox="0 0 240 55" preserveAspectRatio="none" role="img" aria-label="${title}"><title>${title}</title>${data}</svg>`;
}
function renderTenants(a,b){
 const p=policy.toUpperCase();
 const rows=focusNames().map(n=>{
  const x=a.tenants.find(k=>k.name===n),y=b.tenants.find(k=>k.name===n);
  const c=deltaClass(x.first_p95_ms,y.first_p95_ms);
  return `<tr><td>${tag(n)}</td><td>${fmt(x.completed)}<span class="muted"> / ${fmt(x.total)}</span></td>
  <td><div class="ratio"><span class="track"><b style="width:${score(x)}%;background:${color(n)}"></b></span>${percent(x)}</div></td>
  <td><span class="muted">${fmt(y.first_p95_ms)} ${icon("arrow")}</span> <strong class="${c}">${ms(x.first_p95_ms)}</strong></td>
  <td>${fmt(x.timed_out)} / ${fmt(x.rejected)}</td></tr>`;
 });
 $("tenantTable").innerHTML=`<thead><tr><th>${t("tenant")}</th><th>${t("complete")}</th><th>${t("slo")}</th><th>P95 · FIFO ${icon("arrow")} ${p}</th><th>${t("drop")}</th></tr></thead><tbody>${rows.join("")}</tbody>`;
 const x=a.overall,y=b.overall,change=x.slo_hits-y.slo_hits;
 const hits=change===0?tr("达标请求数与 FIFO 相同","The hit count matches FIFO"):
  tr(`${p} 比 FIFO ${change>0?"多":"少"} ${fmt(Math.abs(change))} 条请求达标`,`${p} has ${fmt(Math.abs(change))} ${change>0?"more":"fewer"} hits than FIFO`);
 const d=x.first_p95_ms==null||y.first_p95_ms==null?null:x.first_p95_ms-y.first_p95_ms;
 const tail=d==null?tr("部分策略没有完成的请求，无法比较 P95。","No P95 comparison without completions."):
  d===0?tr("整体 P95 持平。","Overall P95 is unchanged."):
   tr(`整体 P95 ${d>0?"升高":"降低"} ${ms(Math.abs(d))}。`,`Overall P95 is ${ms(Math.abs(d))} ${d>0?"higher":"lower"}.`);
 const cohort=tr("达标率以全部请求为分母，P95 仅统计已完成请求。","Hit rates include all arrivals. P95 covers completions only.");
 $("takeaway").innerHTML=icon("info")+"<span>"+hits+tr("，",". ")+tail+" "+cohort+"</span>";
}
function renderCase(a,b){
 const c=book.config,w=c.weights?.chat??1;
 const demo=publicConfigs.has(c)&&c.scenario==="azure-later"&&policy==="drr"&&c.workers===12&&c.queue===96&&c.per_tenant===0&&c.target_ms===500&&c.quantum===8&&[1,24].includes(w)&&(c.weights?.code??1)===1;
 $("caseNotice").hidden=!demo;
 $("loadCase").hidden=demo;
 $("studySubtitle").textContent=demo?tr(
  `${fmt(a.overall.total)} 条公开请求 · 模拟服务时长 · 首响应目标 ${ms(c.target_ms)}`,
  `${fmt(a.overall.total)} public arrivals · Simulated service · ${ms(c.target_ms)} first-token target`):t("subtitle");
 if(!demo)return;
 const signed=n=>(n>0?"+":"")+fmt(n);
 const chat=run=>run.tenants.find(z=>z.name==="chat").slo_hits;
 const hits=signed(a.overall.slo_hits-b.overall.slo_hits),chatHits=signed(chat(a)-chat(b));
 const rejections=signed(a.overall.rejected-b.overall.rejected),next=w===24?1:24;
 $("caseResult").textContent=tr(
  `对话权重 ${w}，代码权重 1。与 FIFO 相比，达标总数 ${hits}，其中对话 ${chatHits}。拒绝数 ${rejections}。${w===24?"权重 24 由较早的流量选定。":"对话请求达标数是否低于 FIFO？"}`,
  `Chat weight ${w}, code weight 1. Compared with FIFO, total hits ${hits}, chat hits ${chatHits}, rejections ${rejections}. ${w===24?"Weight 24 came from earlier traffic.":"Do chat hits still match FIFO?"}`);
 $("swapWeight").textContent=tr(`试试对话权重 ${next}`,`Try chat weight ${next}`);
}
function renderStudy(){
 const a=active(),b=active("fifo"),x=a.overall,y=b.overall,ns=focusNames();
 const scenario=book.config.scenario;
 $("desc").textContent=t(scenario==="azure-oracle"?"oracleDesc":scenario==="azure-pooled"?"azureDesc":scenario+"Desc");
 renderCase(a,b);
 syncSharedTab();
 $("seedLabel").textContent="Seed "+book.config.seed;
 $("sample").textContent=tr(`${fmt(x.total)} 条请求 · ${ns.length} 租户`,`${fmt(x.total)} requests · ${ns.length} tenants`);
 $("digest").textContent="SHA-256  "+book.trace_sha256.slice(0,12)+"…";
 $("digest").title=book.trace_sha256;
 $("policyName").textContent=t(policy);
 each("[data-p]",b=>b.setAttribute("aria-pressed",String(b.dataset.p===policy)));
 $("legend").innerHTML=ns.slice(0,6).map(n=>`<span class="legend-item"><span class="swatch" style="background:${color(n)}"></span><span class="cut" title="${esc(n)}">${esc(nameOf(n))}</span></span>`).join("")+(ns.length>6?`<span class="tiny">+${ns.length-6}</span>`:"");
 $("kpis").innerHTML=kpi(t("slo"),score(x),score(y),"",true)+kpi(t("p95"),x.first_p95_ms,y.first_p95_ms,"ms")+kpi(t("peak"),a.max_waiting,b.max_waiting);
 histogram();
 weightControls();
 renderTenants(a,b);
 refreshTimeline();
}
