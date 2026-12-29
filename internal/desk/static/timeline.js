// Static tracks and intervals are cached separately. Scrubbing only composites them.
let fraction=1, scene=null, zoom=1, offset=0;
const lanes=8;
function viewport(){
 const duration=Math.max(active("fifo").duration_ms,active().duration_ms,1);
 const from=Math.floor(duration*offset/zoom),to=Math.floor(duration*(offset+1)/zoom);
 return {duration,from,to,total:Math.max(1,to-from)};
}
function jumpTo(i){
 selected=i;
 const r=active().records[i],f=active("fifo").records[i],x=r.worker>=0?r:f.worker>=0?f:r;
 const when=x.start_ms>=0?x.start_ms:x.at_ms;
 workerPage=x.worker>=0?Math.floor(x.worker/lanes):0;
 const {duration}=viewport();
 offset=Math.min(zoom-1,Math.ceil((when+1)*zoom/duration)-1);
 fraction=1;refreshTimeline();
}
function windowOptions(){
 const {duration,from,to}=viewport();
 const options=[1,4,16,64,256].filter(n=>n===1||duration/n>=200);
 $("timeWindow").hidden=options.length<2;
 if(options.length<2)return;
 const pos=v=>Number((v/1000).toFixed(3))+"s";
 const button=(id,name,sign,blocked)=>`<button id="${id}" class="btn" aria-label="${name}" ${blocked?"disabled":""}>${icon(sign)}</button>`;
 $("timeWindow").innerHTML=`<label>${tr("时间范围","Time range")} <select class="compact" id="zoom">${options.map(n=>`<option value="${n}">${n===1?tr("全部","Full"):n+"×"}</option>`).join("")}</select></label>`+
  (zoom>1?button("earlier",tr("上一段","Earlier"),"left",!offset)+`<span class="num">${pos(from)} – ${pos(to)}</span>`+button("later",tr("下一段","Later"),"right",offset>=zoom-1):"");
 $("zoom").value=zoom;
 $("zoom").onchange=e=>{zoom=Number(e.target.value);jumpTo(selected)};
 function pageBy(n){offset+=n;fraction=1;refreshTimeline()}
 if(zoom>1){$("earlier").onclick=()=>pageBy(-1);$("later").onclick=()=>pageBy(1)}
}
function timeLabel(v){
 if(v>=60000)return clockLabel(v);
 if(v>=1000)return (v/1000).toFixed(2)+" s";
 return Math.round(v)+" ms";
}
function clockLabel(v){
 const seconds=Math.floor(v/1000),two=x=>String(x).padStart(2,"0");
 return (seconds>=3600?Math.floor(seconds/3600)+":"+two(Math.floor(seconds/60)%60):String(Math.floor(seconds/60)))+":"+two(seconds%60);
}
function axis(total,width){
 const wanted=total/Math.max(2,Math.floor(width/92));
 const base=10**Math.floor(Math.log10(wanted));
 const regular=[10,15,20,30,60,120,180,300,600,900,1200,1800,3600,7200,10800,21600,43200,86400];
 const clockStep=total>=60000&&regular.find(n=>n*1000>=wanted);
 const step=clockStep?clockStep*1000:Math.max(1,[1,2,5,10].find(k=>k*base>=wanted)*base);
 const end=zoom>1?total:Math.ceil(total/step)*step;
 const unit=end<1000?1:1000;
 const suffix=unit===1?"ms":"s";
 const ticks=[];
 for(let n=0;n<=end;n+=step){
  const label=end>=60000?clockLabel(n):parseFloat((n/unit).toFixed(3))+" "+suffix;
  ticks.push({n,label:(zoom>1?"+":"")+label});
 }
 return {end,ticks};
}
function layer(w,h,dpr){
 const c=document.createElement("canvas");
 c.width=Math.ceil(w*dpr);c.height=Math.ceil(h*dpr);
 const g=c.getContext("2d");g.scale(dpr,dpr);
 return g;
}
function rect(g,x,y,w,h,r,paint){
 g.fillStyle=paint;
 if(w<3||!g.roundRect){g.fillRect(x,y,w,h);return}
 g.beginPath();g.roundRect(x,y,w,h,Math.min(r,w/2));g.fill();
}
function layout(w,dpr){
 const start=workerPage*lanes,rows=Math.min(lanes,book.config.workers-start);
 const tight=w<460,bar=rows>5?15:18,pitch=bar+6;
 const left=tight?35:48,right=w-(tight?16:22),span=right-left;
 const bucket=rows*pitch+26,height=bucket*2+30;
 const bg=layer(w,height,dpr),jobs=layer(w,height,dpr),segments=[];
 const groups=[active("fifo"),active()];
 const {total,from,to}=viewport();
 const scale=axis(total,span),sx=span/scale.end;
 bg.textBaseline="middle";
 bg.textAlign="center";bg.font="11px Segoe UI, Arial, sans-serif";
 for(const {n,label} of scale.ticks){
  const x=left+n*sx;
  bg.fillStyle="#78839b";bg.fillText(label,Math.min(w-bg.measureText(label).width/2-1,x),height-10);
 }
 groups.forEach((run,i)=>{
  const y=i*bucket+19;
  bg.textAlign="left";
  bg.fillStyle=i?"#5145cd":"#465371";bg.font="bold 12px Segoe UI, Arial, sans-serif";
  bg.fillText(run.policy.toUpperCase(),0,y-10);
  bg.font="11px Consolas, monospace";
  for(let k=0;k<rows;k++){
   bg.fillStyle="#727f98";
   bg.fillText("W"+(start+k),1,y+k*pitch+bar/2);
   rect(bg,left,y+k*pitch,span,bar,3,"#f1f3f9");
  }
  for(const {n} of scale.ticks){
   const px=Math.round(left+n*sx)+.5;
   bg.fillStyle="#e1e5ef";bg.fillRect(px,y-4,1,pitch*rows+2);
  }
  jobs.textAlign="center";jobs.textBaseline="middle";jobs.font="500 10.5px Consolas, monospace";
  run.records.forEach((r,k)=>{
   if(r.worker<start||r.worker>=start+rows||r.start_ms<0)return;
   if(r.end_ms<=from||r.start_ms>=to)return;
   const x=left+sx*Math.max(0,r.start_ms-from),top=y+(r.worker-start)*pitch;
   const dx=(Math.min(r.end_ms,to)-Math.max(from,r.start_ms))*sx;
   const width=Math.max(.9,dx-Math.min(1.6,dx*.12));
   rect(jobs,x,top,width,bar,3,color(r.tenant));
   if(r.status==="timeout"&&width>=4){
    jobs.save();jobs.beginPath();jobs.rect(x+.5,top+.5,width-1,bar-1);jobs.clip();
    jobs.strokeStyle="rgba(255,255,255,.50)";jobs.lineWidth=1.4;
    jobs.beginPath();
    for(let z=x-bar;z<x+width;z+=6){jobs.moveTo(z,top+bar);jobs.lineTo(z+bar,top)}
    jobs.stroke();jobs.restore();
   }
   if(width>=31&&r.status==="done"&&jobs.measureText(r.id).width<width-10){
    jobs.fillStyle=r.tenant==="batch"?"#542614":r.tenant==="search"?"#063e38":"#fff";
    jobs.fillText(r.id,x+width/2,top+bar/2+.6);
   }
   segments.push({x,y:top,w:width,h:bar,index:k,run,r});
  });
 });
 return {bg:bg.canvas,jobs:jobs.canvas,width:w,height,dpr,total,sx,left,right,segments};
}
function draw(){
 if(!book||$("lab").hidden)return;
 const c=$("chart"),w=c.clientWidth,dpr=Math.min(3,window.devicePixelRatio||1);
 if(w<100)return;
 if(!scene||scene.width!==w||scene.dpr!==dpr){
  scene=layout(w,dpr);
  c.width=scene.bg.width;c.height=scene.bg.height;
  c.style.height=scene.height+"px";
 }
 const g=c.getContext("2d"),s=scene;
 const cut=fraction===1?s.right:s.left+fraction*s.total*s.sx;
 g.setTransform(1,0,0,1,0,0);g.clearRect(0,0,c.width,c.height);g.drawImage(s.bg,0,0);
 g.save();g.scale(dpr,dpr);g.beginPath();g.rect(0,0,cut,s.height);g.clip();
 g.setTransform(1,0,0,1,0,0);g.drawImage(s.jobs,0,0);g.scale(dpr,dpr);
 for(const hit of s.segments){
  if(hit.index!==selected)continue;
  g.lineWidth=1.8;g.strokeStyle="#24234e";
  g.strokeRect(hit.x-.7,hit.y-1.15,hit.w+1.4,hit.h+2.3);
 }
 g.restore();
 if(fraction<1){
  g.save();g.scale(dpr,dpr);g.fillStyle="#312493";
  g.fillRect(cut,10,1.5,s.height-34);g.restore();
 }
 $("scrub").value=Math.round(fraction*1000);rangeFill($("scrub"));
 $("clock").textContent=(zoom>1?"+":"")+timeLabel(fraction*s.total)+" / "+timeLabel(s.total);
}
function showSelection(){
 const a=active().records[selected],b=active("fifo").records[selected];
 const tt=r=>r.first_at_ms<0?t(r.status):ms(firstDelay(r));
 $("selected").innerHTML=`<strong class="cut" title="${esc(a.id)}">${swatch(a.tenant)} &nbsp;${esc(a.id)}</strong>
 <span>${t("first")} &nbsp;${tt(b)} ${icon("arrow")} <strong>${tt(a)}</strong></span>
 <button class="link" id="inspect">${tr("查看详情","Details")} ${icon("right")}</button>`;
 $("inspect").onclick=()=>{pause();showDetail(selected)};
}
function refreshTimeline(){
 pause();scene=null;$("tip").hidden=true;
 while(zoom>1&&viewport().duration/zoom<200){zoom/=4;offset=Math.floor(offset/4)}
 windowOptions();
 const n=book.config.workers,pages=Math.ceil(n/lanes);
 $("workerWindow").hidden=pages===1;
 if(pages>1){
  $("workerWindow").innerHTML=`<label>${t("workers")} <select id="workersPage" class="compact">${Array.from({length:pages},(_,i)=>`<option value="${i}">W${i*lanes} – W${Math.min(n,(i+1)*lanes)-1}</option>`).join("")}</select></label>`;
  $("workersPage").value=workerPage;
  $("workersPage").onchange=e=>{workerPage=+e.target.value;scene=null;draw()};
 }
 showSelection();draw();
}
function pause(){
 cancelAnimationFrame(tick);tick=0;
 $("play").innerHTML=icon("play");
 $("play").ariaLabel=tr("播放时间线","Play timeline");
}
function flipPlay(){
 if(tick){pause();return}
 if(!scene)return;
 if(fraction===1)fraction=0;
 let last=performance.now();
 const duration=Math.min(20000,Math.max(1200,scene.total));
 function step(now){
  fraction=Math.min(1,fraction+Math.max(0,now-last)*Number($("speed").value)/duration);
  last=now;draw();
  if(fraction>=1){pause();return}
  tick=requestAnimationFrame(step);
 }
 $("play").innerHTML=icon("pause");$("play").ariaLabel=tr("暂停","Pause");
 tick=requestAnimationFrame(step);
}
function hitTest(e){
 if(!scene)return;
 const box=$("chart").getBoundingClientRect(),x=e.clientX-box.left,y=e.clientY-box.top;
 if(fraction!==1&&x>scene.left+fraction*scene.total*scene.sx)return;
 return scene.segments.findLast(s=>x>=s.x&&x<=s.x+s.w+1&&y>=s.y&&y<=s.y+s.h);
}
function wirePlot(){
 const c=$("chart"),tip=$("tip");
 $("play").onclick=flipPlay;
 $("scrub").oninput=e=>{pause();fraction=e.target.value/1000;draw()};
 c.onpointermove=e=>{
  const s=hitTest(e);
  c.style.cursor=s?"pointer":"default";
  if(!s||e.pointerType==="touch"){tip.hidden=true;return}
  const r=s.r;
  tip.innerHTML=`<b>${swatch(r.tenant)}${esc(r.id)} · ${s.run.policy.toUpperCase()}</b><br>
  ${esc(nameOf(r.tenant))} · ${t(r.status)}<br>${t("wait")} ${ms(queueDelay(r))} &nbsp; ${t("first")} ${ms(firstDelay(r))}`;
  tip.hidden=false;
  const top=s.y-tip.offsetHeight-6;
  tip.style.top=(top<0?s.y+s.h+5:top)+"px";
  tip.style.left=Math.max(0,Math.min(s.x,c.clientWidth-tip.offsetWidth))+"px";
 };
 c.onpointerleave=()=>tip.hidden=true;
 c.onclick=e=>{
  const s=hitTest(e);
  if(!s)return;
  selected=s.index;tip.hidden=true;pause();showSelection();draw();
 };
 c.onkeydown=e=>{
  if(e.key==="Enter"){e.preventDefault();pause();showDetail(selected);return}
  if(e.key!=="ArrowLeft"&&e.key!=="ArrowRight")return;
  e.preventDefault();pause();
  jumpTo((selected+(e.key==="ArrowRight"?1:-1)+book.trace.length)%book.trace.length);
 };
 if("ResizeObserver" in window)new ResizeObserver(draw).observe($("plot"));
 window.addEventListener("resize",draw);
}
