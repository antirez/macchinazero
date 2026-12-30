// The turn API remains authoritative. This channel only moves the miner and
// sight between turns in saved state, and wakes the next board poll early.
export class Live {
  constructor(csrf,changed,chatHint){
    this.csrf=csrf;
    this.changed=changed;
    this.chatHint=chatHint;
    this.next=0;
    this.until=0;
    this.frames=[];
  }
  sync(state,now=state?.Now){
    const id=state?.Status==='play'&&!state.Practice&&!document.hidden&&!(state.Out&(1<<state.Seat))&&
      (!state.Board.Reason||state.ChatUntil>now)?state.ID:null;
    if(id!==this.id||state?.Rev!==this.state?.Rev){
      this.frames=[];
      this.last=null;
    }
    this.state=state;
    if(id===this.id)return;
    this.id=id;this.connected=false;
    clearTimeout(this.retry);
    this.stream?.abort();
    if(id)this.watch(id);
  }
  async watch(id){
    const controller=this.stream=new AbortController();
    const timeout=setTimeout(()=>controller.abort(),14000);
    let delay=2200;
    try{
      const res=await fetch('/miniere/watch',{method:'POST',body:new URLSearchParams({csrf:this.csrf,id}),signal:controller.signal});
      if(res.status!==200||!res.body)return;
      const reader=res.body.getReader(),decoder=new TextDecoder();
      let buffer='';
      const start=performance.now();
      while(this.stream===controller&&id===this.id){
        const {value,done}=await reader.read();
        if(done){
          // A deploy ends a healthy stream early. Reopen it without
          // resetting input or the board. Errors keep the longer backoff.
          if(this.connected)delay=performance.now()-start>8000?50:150;
          break;
        }
        buffer+=decoder.decode(value,{stream:true});
        const lines=buffer.split('\n');buffer=lines.pop();
        for(const line of lines){
          if(this.stream===controller&&id===this.id&&line){this.connected=true;this.accept(JSON.parse(line));}
        }
      }
    }catch{
      // The board poll also works on connections that buffer streams.
    }finally{
      clearTimeout(timeout);
      if(this.stream===controller&&this.id===id){
        this.connected=false;
        this.retry=setTimeout(()=>this.watch(id),delay);
      }
    }
  }
  accept(data){
    const [rev,seat,x,angle,weapon,target,power,mode,u,v,ax,ay]=data;
    const s=this.state;
    if(data.length===2&&rev===s.Rev)this.chatHint(data[1]);
    if(rev>s.Rev){this.changed(rev);return;}
    if(data.length!==12||rev!==s.Rev||seat===s.Seat||seat!==(mode===2?s.LastSeat:s.Actor))return;
    if(mode===2&&!s.Retreat)return;
    const tick=performance.now();
    const last=this.frames.at(-1);
    if(last&&tick-last.tick>400)this.frames=[];
    this.frames.push({tick,seat,x,angle,weapon,target,power,mode,u,v,ax,ay});
    if(this.frames.length>4)this.frames.shift();
  }
  // One outstanding sample at most. Coalesce changes on slow links and
  // repeat a resting pose periodically for spectators who just rejoined.
  transmit(now,aim,power){
    if(!this.id||this.sending||now<this.next)return;
    const {ride,exit}=aim;
    if(ride?.sent||exit?.sent)return;
    const [ax,ay]=ride?.attached?ride.hook.anchor:[0,0];
    const target=aim.weapon===3||aim.weapon===7||aim.weapon===9?aim.target:0;
    // Meteor strikes and rope rides never share a frame.
    const u=aim.weapon===7?aim.approach:ride?.x||0;
    const v=aim.weapon===9&&target>=0?aim.targetY:ride?.y||0;
    const pose=[exit?.x??aim.x,aim.angle,aim.weapon,target,power,exit?2:ride?1:0,u,v,ax,ay].join(',');
    this.next=now+80;
    if(this.last===pose&&now<this.until)return;
    this.last=pose;this.until=now+1250;
    const body=new URLSearchParams({csrf:this.csrf,id:this.id,rev:this.state.Rev,pose});
    const controller=new AbortController();
    const timeout=setTimeout(()=>controller.abort(),1300);
    this.sending=true;
    fetch('/miniere/move',{method:'POST',body,signal:controller.signal}).then(r=>{
      if(!r.ok)this.next=performance.now()+2000;
    }).catch(()=>{}).finally(()=>{clearTimeout(timeout);this.sending=false;});
  }
  // Interpolate across one sample interval. Derive standing height from
  // the board on every frame so the feet follow the actual cliff profile.
  sample(now,aim){
    const frames=this.frames;
    if(!frames.length||now-frames.at(-1).tick>2600)return null;
    const t=now-95;
    while(frames.length>1&&frames[1].tick<=t)frames.shift();
    const a=frames[0],b=frames[1]||a;
    const f=b===a||a.mode!==b.mode?0:Math.max(0,Math.min(1,(t-a.tick)/(b.tick-a.tick||1)));
    const mix=k=>Math.round(a[k]+(b[k]-a[k])*f);
    // Mirrored rope angles are a facing change, not a gradual aim change.
    const x=mix('x'),angle=a.mode===1?a.angle:mix('angle');
    if(a.mode===2){
      const r=this.state.Retreat;
      if(!aim.exit||!r)return null;
      return {...aim,exit:{...aim.exit,x,y:r.Walk[x-r.Left]},dir:Math.sign(b.x-a.x)||aim.dir,striding:a.x!==b.x,walk:Math.floor(t/32)};
    }
    if(aim.exit)return null;
    const ride=a.mode===1?{x:mix('u'),y:mix('v'),dir:angle===90?(Math.sign(b.u-a.u)||aim.dir):(angle>90?-1:1),attached:!!a.ax,hook:{anchor:[a.ax,a.ay]}}:null;
    // A landing is a discrete ledge. Never slide its marker through a wall.
    const target=a.weapon!==9&&a.weapon===b.weapon&&a.target>=0&&b.target>=0?mix('target'):a.target;
    return {x,angle,ride,weapon:a.weapon,target,targetY:a.v,approach:a.u,power:mix('power'),dir:angle>90?-1:1,
      striding:a.x!==b.x,walk:Math.floor(t/32)};
  }
}
