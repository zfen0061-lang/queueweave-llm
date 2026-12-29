// Request log. A row's index is identical in all three policy reports.
let page=0,orderBy="arrival",direction=1;
const pageSize=15;
const columns={
 id:r=>r.id,tenant:r=>r.tenant,arrival:r=>r.at_ms,cost:r=>r.cost,
 start:r=>r.start_ms===-1?null:r.start_ms,wait:queueDelay,first:firstDelay,
 end:r=>r.end_ms,status:r=>r.status,
};
function statusTag(r){return `<span class="status ${r.status}">${t(r.status)}</span>`}
function renderFilters(){
 const oldTenant=$("logTenant").value,oldStatus=$("logStatus").value;
 $("logTenant").innerHTML=`<option value="">${tr("全部租户","All tenants")}</option>`+focusNames().map(n=>`<option value="${esc(n)}">${esc(nameOf(n))}</option>`).join("");
 $("logStatus").innerHTML=`<option value="">${tr("全部状态","All statuses")}</option>`+["done","timeout","rejected","tenant_full"].map(n=>`<option value="${n}">${t(n)}</option>`).join("");
 $("logTenant").value=names().includes(oldTenant)?oldTenant:"";
 $("logStatus").value=oldStatus||"";
}
function resetFilters(){
 page=0;direction=1;orderBy="arrival";
 for(const id of ["logTenant","logStatus","search"])$(id).value="";
}
function logPolicy(p){$("logPolicy").value=p;page=0}
function renderLog(){
 const tenant=$("logTenant").value,status=$("logStatus").value;
 const query=$("search").value.toLowerCase().trim(),run=active($("logPolicy").value);
 const records=run.records,read=columns[orderBy];
 let filtered=[];
 records.forEach((r,i)=>{
  if(tenant&&tenant!==r.tenant||status&&status!==r.status)return;
  if(query&&![r.id,r.tenant,nameOf(r.tenant)].some(x=>x.toLowerCase().includes(query)))return;
  filtered.push(i);
 });
 filtered.sort((a,b)=>{
  const x=read(records[a]),y=read(records[b]);
  if(x===y)return a-b;
  if(x==null)return 1;
  if(y==null)return -1;
  return (x<y?-1:1)*direction;
 });
 const pages=Math.ceil(filtered.length/pageSize);
 page=Math.max(0,Math.min(page,pages-1));
 const p=page*pageSize;
 const keys=Object.keys(columns);
 const heading=keys.map(k=>{
  const sort=orderBy===k?direction===1?"ascending":"descending":"none";
  return `<th aria-sort="${sort}"><button data-sort="${k}">${t(k)} ${orderBy===k?icon(direction===1?"up":"lower"):""}</button></th>`;
 }).join("");
 const rows=filtered.slice(p,p+pageSize).map(i=>{
  const r=records[i];
  return `<tr data-row="${i}"><td><button class="link" title="${esc(r.id)}"><span class="cut">${esc(r.id)}</span></button></td><td>${tag(r.tenant)}</td>
 <td>${fmt(r.at_ms)}</td><td>${fmt(r.cost)}</td><td>${fmt(columns.start(r))}</td>
 <td>${fmt(queueDelay(r))}</td><td>${fmt(firstDelay(r))}</td><td>${fmt(r.end_ms)}</td><td>${statusTag(r)}</td></tr>`;
 });
 $("records").innerHTML=`<thead><tr>${heading}</tr></thead><tbody>${rows.join("")||`<tr><td colspan="${keys.length}">${tr("没有符合筛选条件的请求","No matching requests")}</td></tr>`}</tbody>`;
 $("logCount").textContent=tr(`共 ${fmt(filtered.length)} 条 · 单位 ms`,`${fmt(filtered.length)} results · times in ms`);
 $("pageNum").textContent=(pages?page+1:0)+" / "+pages;
 $("prev").disabled=page===0;$("next").disabled=page>=pages-1;
 $("logSummary").textContent=tr("点击请求查看三种策略。到达、开始、结束为时间点，排队与首响应为耗时。","Select a request to compare policies. Arrival, start and end are timestamps. Wait and first token are durations.");
}
function showDetail(i){
 const r=book.trace[i],detail=$("detail");
 const rows=book.runs.map(run=>{
  const x=run.records[i];
  return `<tr><td><strong>${run.policy.toUpperCase()}</strong></td><td>${statusTag(x)}</td><td>${x.worker<0?"—":"W"+x.worker}</td><td>${fmt(queueDelay(x))}</td><td>${fmt(firstDelay(x))}</td><td>${fmt(x.end_ms-x.at_ms)}</td></tr>`;
 });
 $("detailBody").innerHTML=`<div class="dialogInner">
  <div class="row"><h2 style="overflow-wrap:anywhere;min-width:0">${swatch(r.tenant)} <span style="min-width:0">${esc(r.id)}</span></h2>
  <button id="closeDetail" aria-label="${tr("关闭","Close")}" class="btn">${icon("close")}</button></div>
  <div class="sub" style="overflow-wrap:anywhere">${esc(r.tenant)} &nbsp;·&nbsp; ${t("arrival")} ${ms(r.at_ms)} &nbsp;·&nbsp; ${t("cost")} ${r.cost} &nbsp;·&nbsp; ${tr("服务时长","Service")} ${ms(r.service_ms)} &nbsp;·&nbsp; ${tr("时限","Budget")} ${r.deadline_ms?ms(r.deadline_ms):"∞"}</div>
  <div class="table-wrap"><table><thead><tr><th>${tr("策略","Policy")}</th><th>${t("status")}</th><th>${tr("槽位","Worker")}</th><th>${t("wait")}</th><th>${t("first")}</th><th>${tr("总耗时","Elapsed")}</th></tr></thead><tbody>${rows.join("")}</tbody></table></div>
  <p class="small">${tr("单位为毫秒。横线表示没有发生该事件。开始前超时的请求，其排队耗时等于时限。","Times in ms. A dash means the event did not occur. A pre-dispatch timeout spends its budget in the queue.")}</p></div>`;
 const job=document.createElement("button");
 job.className="link";job.style.marginTop="12px";
 job.textContent=tr("定位到时间线","Locate on timeline");
 job.onclick=()=>{
  detail.close();
  if(view==="log")showView("lab",false);
  const duration=viewport().duration;
  if(duration>60000&&zoom===1)zoom=duration>=240000?64:16;
  jumpTo(i);$("chart").scrollIntoView({block:"center"});$("chart").focus({preventScroll:true});
 };
 $("detailBody").firstElementChild.appendChild(job);
 $("closeDetail").onclick=()=>detail.close();
 detail.showModal();
}
function wireLog(){
 const apply=()=>{page=0;renderLog()};
 for(const k of ["logTenant","logStatus","logPolicy"])$(k).onchange=apply;
 $("search").oninput=apply;
 $("clear").onclick=()=>{resetFilters();renderLog()};
 $("prev").onclick=()=>{page--;renderLog()};
 $("next").onclick=()=>{page++;renderLog()};
 $("records").onclick=e=>{
  const sort=e.target.closest("[data-sort]"),row=e.target.closest("[data-row]");
  if(sort){
   const col=sort.dataset.sort;
   direction=orderBy===col?-direction:1;orderBy=col;apply();
   $("records").querySelector(`[data-sort="${col}"]`).focus();
  }else if(row)showDetail(+row.dataset.row);
 };
 $("detail").onclick=e=>{if(e.target===$("detail"))$("detail").close()};
}
