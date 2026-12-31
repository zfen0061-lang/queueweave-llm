// Downloads are local. A frozen input reproduces the trace even if presets change.
function csvField(value){
 if(value==null)return "";
 if(typeof value==="number")return String(value);
 let s=String(value);
 // Keep text labels as text in spreadsheet programs with formula detection.
 if(/^[\s\uFEFF]*[=@+\-＝＋－＠]/u.test(s))s="'"+s;
 return '"'+s.replaceAll('"','""')+'"';
}
function csvReport(){
 const keys=["id","tenant","at_ms","cost","service_ms","first_ms","deadline_ms","status","worker","start_ms","first_at_ms","end_ms"];
 const rows=[["trace_sha256","policy",...keys,"wait_ms","ttft_ms","elapsed_ms","slo_hit"].join(",")];
 for(const r of book.runs){
  for(const x of r.records){
   const first=firstDelay(x);
   rows.push([book.trace_sha256,r.policy,...keys.map(k=>x[k]),queueDelay(x),first,x.end_ms-x.at_ms,Number(x.status==="done"&&first<=book.config.target_ms)].map(csvField).join(","));
  }
 }
 return "\uFEFF"+rows.join("\r\n")+"\r\n";
}
function summaryText(){
 const c=book.config,link=replayLink();
 const rows=book.runs.map(run=>{
  const x=run.overall;
  return "| "+[run.policy.toUpperCase(),x.completed+"/"+x.total,x.slo_hits+" ("+percent(x)+")",ms(x.first_p95_ms),run.max_waiting,x.timed_out,x.rejected].join(" | ")+" |";
 });
 return ["# QueueWeave · "+t("title"),"",tr("虚拟时钟回放。时长由输入给定，未调用推理模型。","Virtual-time replay with supplied durations. No inference engine was called."),"",
  "- QueueWeave "+book.version+" · "+t(c.scenario)+(c.scenario==="custom"||c.scenario.startsWith("azure")?"":" · Seed "+c.seed),
  ...(link?["- ["+tr("在浏览器中重放此设置","Replay these settings in the browser")+"]("+link+")"]:[]),
  ...(c.scenario.startsWith("azure")?[azureCredit]:[]),
  "- Trace SHA-256 \x60"+book.trace_sha256+"\x60",
  "- "+t("workers")+" "+c.workers+" · "+t("queue")+" "+c.queue+" · "+t("per_tenant")+" "+c.per_tenant+" · "+t("quantum")+" "+c.quantum+" · "+t("target_ms")+" "+ms(c.target_ms),"",
  "| "+[tr("策略","Policy"),t("complete"),t("slo"),t("p95"),t("peak"),t("timeout"),tr("拒绝","Rejected")].join(" | ")+" |",
  "| --- | ---: | ---: | ---: | ---: | ---: | ---: |",...rows,"",
  tr("达标要求请求完成且首响应不晚于目标，分母包含所有到达请求。P95 用完成样本的最近秩法计算，横线表示样本为空。","A hit requires completion and a first token within target. The denominator includes every arrival. P95 is nearest rank for completed calls only. A dash means no completions."),"",
  tr("用「可重放配置」一起分享输入。摘要仅标识请求序列，未包含调度参数。","Share the replay input alongside this report. The digest identifies the request sequence only, without settings."),"",
  "## "+tr("运行参数","Settings"),"","\x60\x60\x60json",JSON.stringify(c,null,2).replaceAll("<","\\u003c").replaceAll(">","\\u003e"),"\x60\x60\x60",""].join("\n");
}
function download(kind){
 if(!book)return;
 let data,ext="json",mime="application/json";
 if(kind==="input"){
  data=JSON.stringify({...book.config,scenario:"custom",trace:book.trace});
  if(new Blob([data]).size>maxBytes){
   reportError(tr("展开默认字段后配置超过 6 MiB。请保留原始文件或将请求分组。","Frozen input exceeds 6 MiB after defaults are expanded. Keep the original file or split the trace."));return;
  }
 }else if(kind==="json")data=JSON.stringify(book);
 else if(kind==="md"){data=summaryText();ext="md";mime="text/markdown"}
 else if(kind==="csv"){data=csvReport();ext="csv";mime="text/csv"}
 else if(kind==="timings"){data=timingSample;ext="csv";mime="text/csv"}
 else if(kind==="example")data=JSON.stringify(demo,null,2);
 else return;
 const a=document.createElement("a");
 a.href=URL.createObjectURL(new Blob([data],{type:mime+";charset=utf-8"}));
 a.download=kind==="timings"?"timings.csv":"queueweave-"+(kind==="example"?"example":book.trace_sha256.slice(0,10)+"-"+kind)+"."+ext;
 document.body.append(a);a.click();a.remove();setTimeout(()=>URL.revokeObjectURL(a.href),30000);
 notify(tr("已生成 ","Prepared ")+a.download);
}
