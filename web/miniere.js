import {renderer, paintWeapon, names, Camera, shotPower, health, stickOffset, teleport, landingAt} from './miniere-art.js?v=26';
import {Live} from './miniere-live.js?v=6';
import {MatchChat,portrait} from './miniere-chat.js?v=3';
import {hook,Swing} from './miniere-rope.js?v=5';

const $=id=>document.getElementById(id);
const showBalance=$('balance') && trackBalance($('balance'));
const world=$('world'), art=renderer(world);
const pad=[...$('weapons').querySelectorAll('button')];
const {csrf,price,prize,airTurn,suddenDeath}=document.body.dataset;
let {ticket}=document.body.dataset;
const camera=new Camera();
let state, animation, nextCheck, synced=0, busy=false, pending, aim, charge, pressed=0;
let disconnected=false;
const live=new Live(csrf,()=>{if(!busy)schedule(0);},seq=>chat.hint(seq));
const jumping=/*t:mine_jump*/'Jumping';
const crews=[/*t:mine_gold*/'Gold',/*t:mine_blue*/'Blue'];
const clamp=(v,lo,hi)=>Math.min(hi,Math.max(lo,v));
const practice=()=>state?.Practice;
const clock=()=>state.Now+(performance.now()-synced)/1000;
const chat=new MatchChat(csrf,clock,live);
const expired=()=>state?.Status==='play'&&!practice()&&clock()>=state.Deadline;
const myTurn=()=>state?.Status==='play'&&!disconnected&&!expired()&&!state.Board.Reason&&!animation&&state.Actor===state.Seat&&clock()>=state.Ready;
const canAct=()=>!charge&&!pending&&myTurn()&&!aim?.ride&&!aim?.exit&&(!busy||busy==='poll');
const rope=8;
const canRehook=()=>aim?.ride?.canRehook&&!disconnected&&!expired();
const held=new Set();
const touch=matchMedia('(pointer:coarse)').matches;
const landscape=matchMedia('(pointer:coarse) and (orientation:landscape) and (max-height:610px)');
const stick=$('stick'),armory=$('armory'),trigger=$('fire');
let grip,fireTouch;
const hints=[
  touch?/*t:mine_hint_rocket_tap*/'Rocket · Tap to aim. Hold Fire, then release.':/*t:mine_hint_rocket*/'Rocket · Aim ↑ ↓ · Hold Space to fire.',
  /*t:mine_hint_banana*/'Banana · Splits into five bouncing bombs.',
  /*t:mine_hint_scatter*/'Scatter · Five pellets. Strongest up close.',
  /*t:mine_hint_drill*/'Drill · Pick a column to bore through rock.',
  /*t:mine_hint_grenade*/'Grenade · Select again to change fuse.',
  /*t:mine_hint_vortex*/'Vortex · Pulls miners in before it bursts.',
  /*t:mine_hint_rail*/'Rail · Pierces miners and thin walls.',
  /*t:mine_hint_meteors*/'Meteors · Pick a spot. Select again to reverse direction.',
  touch?/*t:mine_hint_rope_tap*/'Rope · Aim at rock, tap Hook, then Release and hook again.':/*t:mine_hint_rope*/'Rope · Aim at rock. Space to hook, release and hook again.',
  /*t:mine_hint_teleport*/'Teleport · Pick a ledge. Ends your turn.'
];
const overhead=w=>w===3||w===7;
const targeted=w=>overhead(w)||w===teleport;
const adjustable=w=>!targeted(w)&&w!==2&&w!==6&&w!==rope;
const reduced=matchMedia('(prefers-reduced-motion: reduce)');
let audio, output, sound=true;
// Browsers require a gesture to start Web Audio, including after a reconnect.
function unlock(){
  if(!sound||audio?.state==='running')return;
  try{
    if(!audio){
      audio=new AudioContext();
      output=audio.createGain();output.connect(audio.destination);
    }
    audio.resume().catch(()=>{});
  }catch{
    sound=false;$('sound').hidden=true;
  }
}
document.addEventListener('pointerdown',unlock);
document.addEventListener('keydown',unlock);
document.addEventListener('click',unlock);
function tone(from,to,duration,delay=0,volume=.04,type='square') {
  if(!sound||!output)return;
  const start=audio.currentTime+delay;
  const source=audio.createOscillator(),gain=audio.createGain();
  source.type=type;
  source.frequency.setValueAtTime(from,start);
  source.frequency.exponentialRampToValueAtTime(to,start+duration);
  gain.gain.setValueAtTime(volume,start);
  gain.gain.exponentialRampToValueAtTime(.0001,start+duration);
  source.connect(gain);gain.connect(output);
  source.start(start);source.stop(start+duration);
}
function fanfare(win=true){
  (win?[392,494,587,784,988,1175]:[392,330,294,247,196]).forEach((n,i)=>tone(n,n,.35,.095*i,.035));
}
// Two short notes for the lobby. The duel starts with a double beat and
// a longer, higher chord, distinct from the ordinary turn signal.
function rivalCue(joined){
  const [a,b]=joined?[659,988]:[494,294];
  tone(a,a,.19,0,.045);
  tone(b,b,.3,.115,.045);
}
function duelStart(){
  for(const beat of [0,.16]){
    tone(392,392,.16,beat,.055);
    tone(147,73,.18,beat,.13,'triangle');
  }
  tone(784,784,.65,.34,.06);
  tone(1175,1175,.6,.34,.065,'triangle');
}
function noise(duration,filter,volume) {
  if(!sound||!output)return;
  const buffer=audio.createBuffer(1,Math.floor(audio.sampleRate*duration),audio.sampleRate);
  const a=buffer.getChannelData(0);
  let sample=0;
  for(let i=0;i<a.length;i++){
    sample+=(Math.random()*2-1-sample)*filter;
    a[i]=sample*(1-i/a.length)**3*volume;
  }
  const b=audio.createBufferSource();
  b.buffer=buffer;b.connect(output);b.start();
}
function launch(w){
  switch(w){
    case 0:
      noise(.42,.55,.44);tone(145,38,.22,0,.18,'triangle');tone(350,940,.32,0,.05,'sawtooth');break;
    case 1:
      tone(410,900,.15);tone(900,280,.4,.12,.045,'triangle');break;
    case 2:
      noise(.22,.85,.77);tone(130,42,.16,0,.19,'triangle');break;
    case 3:
      for(let i=0;i<7;i++)tone(260-i*19,75,.115,i*.068,.048,'sawtooth');
      break;
    case 4:
      noise(.11,.22,.33);tone(230,70,.15,0,.11,'triangle');tone(1240,880,.1,.06,.025);break;
    case 5:
      tone(160,700,.5,0,.066,'triangle');tone(321,1400,.48,0,.032,'sine');break;
    case 6:
      tone(1960,110,.25,0,.074,'sawtooth');tone(780,62,.32,0,.15,'triangle');noise(.25,.68,.38);break;
    case 7:
      for(let i=0;i<3;i++)tone(810,92,.64,i*17/60,.045,'sawtooth');
      break;
    case teleport:
      tone(220,1760,.39,0,.085,'triangle');
      tone(1760,440,.32,.4,.065,'triangle');
      for(const [i,n] of [880,1320,1760].entries())tone(n,n,.21,.65+i*.065,.028,'sine');
      break;
  }
}
function effects(a){
  const {Impacts:events,Weapon:w}=a.shot;
  if(w===4&&a.frame<(a.shot.Fuse||2)*60&&a.frame<a.shot.Flights[0].Path.length-1){
    const tick=Math.floor(a.frame/15);
    if(tick!==a.tick){tone(660+tick*50,490,.07,0,.032,'square');a.tick=tick;}
  }
  // Several pellets may strike on the same frame. Play a single transient
  // for the group, and skip old events when returning to a background tab.
  let blast=0;
  a.event??=0;
  while(a.event<events?.length&&events[a.event].At<=a.frame){
    const e=events[a.event++];
    if(a.frame-e.At>6)continue;
    if(e.Effect==='blast')blast=Math.max(blast,e.R);
    else if(e.Effect==='fuse'){
      a.phase=/*t:mine_dynamite*/'Dynamite!';
      noise(.28,.92,.16);tone(730,1490,.21,0,.033,'triangle');
    }
    else if(e.Effect==='pull'){
      tone(880,52,.59,0,.092,'triangle');tone(435,67,.63,0,.051,'sawtooth');
    }else if(e.Effect==='bounce'){
      tone(850,460,.1,0,.045,'triangle');tone(1400,810,.09,.015,.025,'sine');
    }else if(e.Effect==='splash'){
      noise(.41,.6,.36);tone(250,580,.21,0,.04,'triangle');
    }else if(e.Effect==='bore'&&w===3){
      noise(.082,.47,.29);tone(112,60,.072,0,.06,'triangle');
    }else if(e.Effect==='spark')tone(1550,480,.1,0,.055,'triangle');
  }
  if(!blast)return;
  if(blast===22)a.phase=/*t:mine_chain*/'Chain reaction';
  const size=blast/20;
  noise(.12+size*.54,.5-size*.3,.34+.61*size);
  tone(245-95*size,36,.12+size*.33,0,.19*size,'triangle');
  if(blast>12)tone(96,34,.43,.09,.095,'sine');
  if(w===5)tone(85,920,.28,0,.065,'triangle');
}
// A soft heel and a few grains of loose shale. Alternate the two boots
// and vary the grit so a held direction doesn't produce a metronome.
let boot=0;
function footstep(){
  if(!sound||!output)return;
  const heavy=++boot%2;
  const n=audio.sampleRate;
  const clip=audio.createBuffer(1,Math.floor(n*.105),n);
  const a=clip.getChannelData(0);
  let dust=0;
  const pitch=heavy?78:95,grit=.021+Math.random()*.018;
  for(let i=0;i<a.length;i++){
    const t=i/n;
    dust+=.24*(Math.random()*2-1-dust);
    const heel=Math.sin(2*Math.PI*pitch*t)*Math.exp(-t*62);
    const scrape=Math.exp(-Math.abs(t-grit)*85);
    a[i]=(.065*heel+dust*(.09*scrape+.06*Math.exp(-t*80)))*Math.min(1,t*500);
  }
  const step=audio.createBufferSource();
  step.buffer=clip;step.connect(output);step.start();
}
$('sound').onclick=()=>{
  sound=!sound;
  unlock();
  if(output)output.gain.value=sound?1:0;
  $('sound').setAttribute('aria-pressed',String(sound));
  if(sound)tone(440,880,.22);
};
$('expand').hidden=!document.fullscreenEnabled;
$('expand').onclick=()=>document.fullscreenElement?document.exitFullscreen():document.documentElement.requestFullscreen();
$('help').onclick=()=>{
  cancelInput();
  $('rules').showModal();
  $('instructions').scrollTop=0;
};
document.querySelector('header').classList.remove('loading');

let messageTimer;
function message(text,ms=4200) {
  $('message').textContent=text;
  $('message').hidden=!text;
  clearTimeout(messageTimer);
  if(text&&ms)messageTimer=setTimeout(()=>message(''),ms);
}

// Only one board request in flight per tab. A lost write is always reconciled
// by polling. The tab never automatically submits another entry or shot.
function schedule(delay) {
  clearTimeout(nextCheck);
  // Keep the queue alive in another tab so its match signal can be heard.
  if(document.hidden&&state?.Status!=='waiting')return;
  nextCheck=setTimeout(()=>send(state?.Paired?'ready':'poll'),delay);
}
function interrupt(){
  disconnected=true;
  pending=null;
  cancelInput();
  if(aim)aim.ride=aim.exit=null;
  message(/*t:mine_interrupted*/'Connection interrupted. Checking the game…',0);
  refresh(true);
}
async function send(op,params={}) {
  const polling=op==='poll'||op==='ready';
  if(busy){
    // A click during a heartbeat still belongs to the turn on screen.
    if(!polling&&busy==='poll'&&!pending){
      const snapshot=state;
      pending=()=>{
        if(state?.ID===snapshot?.ID&&state?.Rev===snapshot?.Rev&&state?.Status===snapshot?.Status)send(op,params);
      };
    }
    return;
  }
  if(!polling)message('');
  clearTimeout(nextCheck);
  busy=polling?'poll':op;
  const controller=new AbortController();
  const timeout=setTimeout(()=>controller.abort(),7000);
  try{
    const body=new URLSearchParams({csrf,op,id:state?.ID||'',rev:state?.Status==='play'?state.Rev:-1,slots:pad.length,...params});
    if(op==='join'||op==='practice')body.set('ticket',ticket);
    const res=await fetch(polling?'/miniere/poll':'/miniere',{method:'POST',body,signal:controller.signal});
    if(!res.ok){
      if(res.status===401||res.status===403)throw Error(/*t:mine_session*/'Session expired. Reload to continue.');
      if(res.status===429)throw Error(/*t:mine_slow*/'Please slow down. Retrying shortly.');
      const doc=new DOMParser().parseFromString(await res.text(),'text/html');
      throw Error(doc.querySelector('main .notice,main .error,main p')?.textContent.trim().slice(0,120)||/*t:mine_failed*/'Could not complete the move.');
    }
    let data=await res.json();
    showBalance?.(data.Balance,data.BalanceSeq,data.Held);
    if(data.Status==='unchanged')data={...state,Now:data.Now,Balance:data.Balance,ChatSeq:data.ChatSeq};
    const resumed=disconnected;
    if(resumed){disconnected=false;message('');}
    if(data.Ticket)ticket=data.Ticket;
    const prev=state;
    const frame=live.frames.at(-1);
    const watched=frame&&performance.now()-frame.tick<2600&&frame.seat===data.LastSeat?frame:null;
    state=data;synced=performance.now();
    live.sync(data);
    if(data.Status==='waiting') {
      selected=null;
      $('mode').textContent=modeLabel(data.Size);
      const was=prev?.ID===data.ID?prev.Players:[];
      if(data.Players.length>Math.max(1,was.length))rivalCue(true);
      else if(data.Players.length<was.length)rivalCue(false);
      schedule(1100);
    }else if(data.Status==='play') {
      const wasPlaying=prev?.ID===data.ID && prev.Status==='play';
      const left=wasPlaying&&(data.Out&~prev.Out);
      if(left&&!data.Board.Reason){
        const seat=Math.log2(left&-left);
        message(seat===data.Seat?/*t:mine_forfeited*/'You forfeited your seat.':data.Players[seat]+/*t:mine_left*/' is out of the match.');
      }
      // A teammate leaving in the background doesn't restart an action.
      const onlyDeparture=left&&!data.Board.Reason&&data.Board.Turn===prev.Board.Turn&&
         data.Board.Jumped===prev.Board.Jumped&&!!data.Retreat===!!prev.Retreat;
      if(!wasPlaying)seatPlayers(data);
      if(!onlyDeparture&&(!wasPlaying||prev.Rev!==data.Rev)){
        cancelInput();
        if(!wasPlaying){camera.scale(1);message('');if(practice())tone(330,660,.19);}
        if(wasPlaying&&prev.Retreat&&data.Board.Turn===prev.Board.Turn&&data.Last?.Shooter===prev.Last.Shooter){
          // A retreat is a continuation, never replay the shot a second time.
          if(!animation)prepare(watched?.mode===2?null:data.Last.Exit);
        }else if(wasPlaying && data.Last && (practice()||data.Board.Reason||!data.Last.End||data.Now<data.Ready) && (data.Rev===prev.Rev+1 ||
          (data.Last.Shooter===prev.Board.Active && data.Board.Turn===prev.Board.Turn+1))){
          // A complete ride, shot and retreat can arrive in one poll.
          replay(prev.Board,data.Last,watched);
        }else{
          animation=null;
          const starting=prev?.Status==='waiting'&&prev.ID===data.ID&&!practice();
          prepare(null,starting);
          if(wasPlaying&&!left&&!data.Last&&!data.Board.Reason&&data.Board.Turn===prev.Board.Turn+1){
            message(prev.Actor===data.Seat?/*t:mine_missed_turn*/'Time’s up. %s plays next.'.replace('%s',data.Players[data.Actor]):data.Players[prev.Actor]+/*t:mine_missed*/' missed a turn.');
          }
        }
      }else if(!animation&&((resumed&&data.Retreat)||(aim.exit?.own&&(!data.Retreat||data.Now>=data.Ready))))prepare();
      if(!data.Board.Reason) {
        if(!practice())schedule(data.Out&(1<<data.Seat)?0:Math.min(myTurn()||live.connected?2250:990,Math.max(150,(data.Deadline-data.Now)*1000)));
        else if(data.Board.Active>=4)schedule(Math.max(450,(data.Ready-data.Now)*1000+120));
      }
    }else{
      if(prev?.Status==='waiting'){
        rivalCue(false);
        if(op!=='cancel')message(/*t:mine_cancelled*/'Match cancelled. No charge.');
      }
      if(prev?.Status==='play'&&op!=='dismiss')message(/*t:mine_expired*/'Your seat expired or was forfeited.');
      cancelInput();animation=null;
      const counts=data.Queues||[0,0,0];
      if(op==='join'&&params.existing){
        counts[formats.findIndex(f=>f.n===params.size)]=0;
        message(/*t:mine_unavailable*/'That game is no longer waiting. No charge.');
      }
      showGames(counts);
      clearTimeout(queueTimer);
      queueTimer=setTimeout(listQueues,3000);
    }
    display();
  } catch(e) {
    if(e instanceof TypeError||e.name==='AbortError')interrupt();
    else message(e.message);
    schedule(2400);
  } finally{
    clearTimeout(timeout);
    busy=false;
    if(op==='rope'&&aim?.ride?.sent){aim.ride=null;refresh(true);}
    if(op==='retreat'&&aim?.exit?.sent)aim.exit=null;
    const next=pending;pending=null;next?.();
  }
}

// Only replay the approach when it wasn't already visible on this client.
function replay(before,shot,watched){
  const own=state.LastSeat===state.Seat;
  const seen=own||watched&&watched.mode!==2;
  const route=shot.Route||[];
  const movement=shot.Jump||shot.Rope&&!shot.End;
  if(!movement&&!camera.fitted)resumeCamera();
  if((own||watched?.mode===1)&&movement&&shot.Rope){
    animation=null;
    prepare();
    tone(150,60,.13);
    return;
  }
  const hold=seen||movement?0:practice()?60:18;
  // The next poll can deliver the shot while the jump is still in flight.
  if(animation?.movement&&before.Jumped&&shot.Landing){
    Object.assign(animation,{shot,hold,route,movement});
    return;
  }
  let skip=before.Jumped?shot.Landing:0;
  if(seen&&shot.Jump)skip=shot.Takeoff;
  else if(seen&&(!shot.Landing||before.Jumped||watched?.mode===1))skip=route.length;
  animation={before,shot,hold,route,skip,movement,start:performance.now(),hp:before.Miners.map(m=>m.HP),fallen:[]};
  pressed=0;
  animate(animation,animation.start);
}
function tally(a){
  const b=state.Board;
  let changed=false;
  for(const d of a.shot.Tally){
    if(a.frame<d.At)break;
    const i=d.Miner,m=b.Miners[i];
    const hp=health(a.before.Miners[i].HP,m.HP,d,a.frame);
    if(a.counting!==i&&a.frame<d.Stop){
      a.counting=i;
      a.phase=names[i]+/*t:mine_hit*/' hit';
    }
    const last=a.hp[i];
    if(last===hp)continue;
    a.hp[i]=hp;
    changed=true;
    if(!hp){
      a.fallen[i]=d.Stop;
      if(a.frame-d.Stop>6)continue;
      a.phase=names[i]+/*t:mine_out*/' out';
      noise(.21,.36,.38);tone(215,60,.18,0,.08,'triangle');
      tone(410,245,.14,.15,.043,'triangle');
    }else if(a.frame<d.Stop&&Math.floor(hp/8)!==Math.floor(last/8)){
      tone(280+hp*4,195+hp*4,.037,0,.021,'triangle');
    }
  }
  if(changed)score(a.before,a.hp);
}

function animate(a,now){
  const elapsed=a.skip+Math.max(0,Math.floor((now-a.start)*.06));
  const {shot,route,hold}=a;
  a.frame=elapsed-route.length-hold;
  a.position=route[Math.min(elapsed,route.length-1)];
  a.anchor=shot.Rope?.Spans
    ? shot.Rope.Spans.find(r=>elapsed>=r.Start&&elapsed<r.Release)?.Anchor??null
    : shot.Rope&&elapsed>=shot.Takeoff&&elapsed<shot.Rope.Release?shot.Rope.Anchor:null;
  a.step=0;
  if(elapsed>=shot.Takeoff&&elapsed<shot.Landing){
    a.step=-1;
    if(shot.Rope){a.phase=a.anchor?/*t:mine_swing*/'Swinging':/*t:mine_landing*/'Landing';return;}
    if(a.phase!==jumping){
      tone(185,710,.26,0,.055);tone(460,220,.28,.3,.04,'triangle');
    }
    a.phase=jumping;
    return;
  }
  if(a.phase===jumping){
    noise(.18,.28,.48);tone(165,48,.15,0,.1,'triangle');
  }
  if(elapsed<route.length){
    a.phase=/*t:mine_moving*/'Moving';
    a.step=elapsed;
    const step=Math.floor(elapsed/10);
    if(step!==a.beat){footstep();a.beat=step;}
  }else if(a.movement){
    animation=null;
    if(shot.Rope)prepare();
    else {aim.x=state.Board.Miners[state.Board.Active].X;aim.walk=0;}
    display();
  }else if(a.frame<0){
    const weapon=pad[shot.Weapon].getAttribute('aria-label');
    a.phase=(practice()?'CPU':/*t:mine_rival*/'Rival')+' · '+weapon;
    if(adjustable(shot.Weapon))a.power=Math.round(shot.Power*(1+a.frame/hold));
  }else{
    if(!a.fired){launch(shot.Weapon);a.fired=true;a.phase=shot.Weapon===teleport?/*t:mine_teleporting*/'Teleporting':/*t:mine_shot*/'Shot fired';}
    effects(a);
    if(shot.Tally)tally(a);
    if(a.frame>=shot.End){
      animation=null;prepare(state.Last?.Exit);display();
    }
  }
}

let focusedTurn='';
function prepare(exitPath,starting=false){
  const b=state.Board, i=b.Active;
  const elevation=b.Miners[i].Y>135?22:34;
  const dir=b.Miners[i].X<240?1:-1;
  aim={x:b.Miners[i].X,dir,angle:dir===1?elevation:180-elevation,weapon:0,target:-1,approach:1,walk:0,fuse:2};
  const shooter=state.Last?.Shooter;
  if(!b.Reason&&state.Retreat&&clock()<state.Ready){
    const m=b.Miners[shooter];
    aim.exit={i:shooter,x:m.X,y:m.Y,own:state.LastSeat===state.Seat,
      end:Math.min(3,state.Ready-clock()-.4)*1000+performance.now()};
  }else if(exitPath?.length&&state.LastSeat!==state.Seat){
    aim.exit={i:shooter,x:exitPath[0][0],y:exitPath[0][1],path:exitPath,start:performance.now()};
  }
  // Wait for the previous shooter's retreat. A rope landing or a poll can
  // prepare the same turn again without a second close-up.
  const turn=state.ID+':'+b.Turn;
  if(!b.Reason&&!aim.exit&&turn!==focusedTurn){
    focusedTurn=turn;
    aim.focusUntil=performance.now()+720;
    aim.startAngle=aim.angle;
  }
  resumeCamera();
  if(b.Reason)fanfare(b.Winner===state.You);
  else if(starting)duelStart();
  else if(!aim.exit&&state.Actor===state.Seat)tone(587,784,.25,.03);
  updateAim();
}

// The seat order stays fixed through handoffs, including substitutions.
const strips=document.querySelectorAll('.faces');
let faces=[];
function seatPlayers(data){
  for(const strip of strips)strip.replaceChildren();
  faces=[];
  if(data.Size<=2)return;
  faces=data.Players.map((name,i)=>{
    const face=document.createElement('span');
    face.className=i===data.Seat?'face self':'face';
    face.title=name+(i===data.Seat?/*t:mine_you*/' (you)':'');
    face.setAttribute('aria-hidden','true');
    if(data.Avatars?.[i])face.append(portrait(data.Avatars[i]));
    else face.textContent=name[0];
    strips[i%2].append(face);
    return face;
  });
}

// A committed shot advances the server's turn before the viewer has seen
// the explosion and retreat. Keep the HUD and roster on the same player.
function visibleSeat(){
  if(animation||aim?.exit)return state.LastSeat;
  return state.Board.Reason?-1:state.Actor;
}
function score(b,values){
  for(let i=0;i<2;i++){
    const hp=b.Miners.slice(i*4,i*4+4).reduce((sum,m,j)=>sum+(values?values[i*4+j]:m.HP),0);
    $('points'+i).textContent=hp;
    $('hp'+i).value=hp;
  }
}

function showPlayers(){
  const seat=visibleSeat(),team=state.Size>2;
  const turn=$('status').parentElement;
  if(team&&seat>=0)turn.dataset.crew=seat%2;
  else delete turn.dataset.crew;
  faces.forEach((face,i)=>{
    face.classList.toggle('acting',i===seat);
    face.classList.toggle('gone',!!(state.Out&(1<<i)));
  });
  for(let i=0;i<2;i++){
    const crew=strips[i].closest('.crew');
    const name=team?crews[i]:state.Players[i];
    const active=team&&seat%2===i;
    crew.disabled=!team;
    crew.classList.toggle('ours',team&&state.You===i);
    const label=$(i?'blue':'gold');
    label.textContent=active?state.Players[seat]:name;
    $('hp'+i).setAttribute('aria-label',/*t:mine_health*/'%s health'.replace('%s',name));
    if(team){
      let description=name+(i===state.You?/*t:mine_your_team*/' (your team)':'');
      description+=/*t:mine_team_health*/', %s health'.replace('%s',$('points'+i).textContent);
      if(active)description+=/*t:mine_player_turn*/', %s playing'.replace('%s',state.Players[seat]);
      crew.setAttribute('aria-label',description+/*t:mine_show_teams*/'. View teams');
    }else crew.removeAttribute('aria-label');
  }
}

const loginURL=n=>'/login?next='+encodeURIComponent('/miniere?size='+n);
const modeLabel=n=>n===2?/*t:mine_miners*/'Four miners per team':n+/*t:mine_players*/' players · Random teams';
function enterGame(n,existing){
  if(+$('balance').textContent<+price)message(/*t:mine_low*/'You need %s streetcred. Practice is free.'.replace('%s',price));
  else send('join',{size:n,existing:existing?1:0});
}

// Each format has at most one joinable game. Keep the same buttons on
// refresh so the list doesn't interrupt keyboard focus or a touch.
const online=$('join')||$('login');
const formats=[...document.querySelectorAll('[data-size]')].map(button=>{
  const n=+button.dataset.size;
  const row=$('openGame').content.firstElementChild.cloneNode(true);
  row.hidden=true;
  row.querySelector('strong').textContent=button.textContent;
  const join=row.querySelector('.button');
  join.setAttribute('aria-label',($('join')?/*t:mine_join*/'Join ':/*t:mine_login*/'Log in to join ')+button.textContent+/*t:mine_for*/' for '+price+' streetcred');
  if($('join'))join.onclick=()=>enterGame(n,true);
  else join.href=loginURL(n);
  $('gameList').append(row);
  // With any open games, give each remaining format its own Start
  // button. A queue update can never retarget a paid click.
  const start=online.cloneNode(true);
  start.removeAttribute('id');
  start.hidden=true;
  start.querySelector('.matchAction').textContent=($('join')?/*t:mine_start*/'Start %s':/*t:mine_login_format*/'Log in · %s').replace('%s',button.textContent);
  if($('join'))start.onclick=()=>enterGame(n,false);
  else start.href=loginURL(n);
  $('practice').before(start);
  const format={button,row,n,start};
  button.onclick=()=>chooseSize(format);
  return format;
});
const initialSize=Number(new URLSearchParams(location.search).get('size'));
let selected=formats.find(f=>f.n===initialSize);
function chooseSize(format){
  selected=format;
  for(const f of formats)f.button.setAttribute('aria-pressed',f===selected);
  $('mode').textContent=modeLabel(selected.n);
  if($('login'))$('login').href=loginURL(selected.n);
}
function showGames(counts){
  for(const [i,{row,n}] of formats.entries()){
    const count=counts[i];
    row.hidden=!count;
    const label=row.querySelector('.seats span'),text=count+' / '+n;
    if(count&&label.textContent!==text)label.textContent=text;
  }
  const open=formats.filter(f=>!f.row.hidden).length;
  if(open)$('menu').dataset.games=open;
  else delete $('menu').dataset.games;
  $('sizes').hidden=online.hidden=!!open;
  for(const f of formats)f.start.hidden=!open||!f.row.hidden;
  if(!open)chooseSize(selected||formats[0]);
  else $('mode').textContent=open===formats.length?/*t:mine_choose*/'Choose a game to join':/*t:mine_join_or_start*/'Join or start a game';
}
if($('join'))$('join').onclick=()=>{if(selected&&!online.hidden)enterGame(selected.n,false);};
let queueTimer;
async function listQueues(){
  clearTimeout(queueTimer);
  if(document.hidden||state?.Status!=='lobby')return;
  const lobby=state,req=new AbortController();
  const timeout=setTimeout(()=>req.abort(),4000);
  try{
    const res=await fetch('/miniere/queues',{credentials:'omit',cache:'no-store',signal:req.signal});
    if(res.ok){
      const counts=await res.json();
      if(state===lobby)showGames(counts);
    }
  }catch{
    // Keep the last list until the next refresh. Joining rechecks the seat.
  }finally{
    clearTimeout(timeout);
    if(state===lobby)queueTimer=setTimeout(listQueues,3000);
  }
}

function roster(){
  $('roster').replaceChildren(...crews.map((name,i)=>{
    const section=document.createElement('section'),title=document.createElement('h3');
    title.textContent=name;
    section.append(title);
    for(let j=i;j<state.Size;j+=2){
      const row=document.createElement('div');
      row.append(faces[j].cloneNode(true),state.Players[j]+(j===state.Seat?/*t:mine_you*/' (you)':''));
      if(state.Out&(1<<j))row.className='gone';
      else if(j===visibleSeat())row.className='acting';
      section.append(row);
    }
    return section;
  }));
}
for(const button of document.querySelectorAll('.crew'))
  button.onclick=()=>{cancelInput();roster();$('teams').showModal();};

function display() {
  const playing=state.Status==='play', waiting=state.Status==='waiting';
  document.body.classList.toggle('playing',playing);
  $('ranking').inert=playing||waiting;
  $('hud').hidden=$('controls').hidden=!playing;
  $('strip').hidden=$('menu').hidden=playing;
  $('lobby').hidden=waiting;
  $('queue').hidden=!waiting;
  $('searching').hidden=!!state.Paired;
  $('paired').hidden=!state.Paired;
  $('result').hidden=true;
  if(waiting){
    delete $('menu').dataset.games;
    const count=state.Players.length,size=state.Size;
    $('occupancy').textContent=count+' / '+size+/*t:mine_waiting*/' players · No charge yet';
    $('places').replaceChildren(...Array.from({length:size},(_,i)=>{
      const slot=document.createElement('i');
      if(i<count)slot.className='filled';
      return slot;
    }));
  }
  if(!playing||state.Board.Reason)$('teams').close();
  if(!playing){chat.reset();return;}
  const b=animation?.before||state.Board;
  score(b,animation?.hp);
  showPlayers();
  if($('teams').open)roster();
  $('wind').textContent=b.Wind===0?/*t:mine_calm*/'Calm':(/*t:mine_wind*/'Wind '+(b.Wind<0?'<< ':'')+Math.abs(b.Wind)+(b.Wind>0?' >>':''));
  if(!animation&&b.Reason){
    $('result').hidden=false;
    $('rating').hidden=!state.Elo;
    if(state.Elo){
      const {Rating,Delta}=state.Elo;
      $('rating').textContent='Elo '+Rating+' ('+(Delta>0?'+':'')+Delta+')';
    }
    $('winner').textContent=b.Winner<0?/*t:mine_draw*/'Draw':b.Winner===state.You?/*t:mine_victory*/'Victory!':/*t:mine_defeat*/'Defeat';
    const won=practice()?0:b.Winner<0?prize/2:b.Winner===state.You?+prize:0;
    let reason=b.Reason==='Knockout'?/*t:mine_knockout*/'Knockout':b.Reason;
    if(reason==='Disconnected'){
      if(state.Size>2)reason=/*t:mine_team_out*/'%s out of players'.replace('%s',crews[1-b.Winner]);
      else reason=b.Winner===state.You?/*t:mine_opponent_offline*/'Opponent missed 3 turns offline':/*t:mine_you_offline*/'You missed 3 turns offline';
    }else if(reason==='Time out'||reason==='Forfeit'){
      if(state.Size===2&&b.Winner!==state.You){
        reason=reason==='Time out'?/*t:mine_you_timeout*/'You timed out':/*t:mine_you_left*/'You forfeited';
      }else{
        const loser=state.Size>2?crews[1-b.Winner]:/*t:mine_opponent*/'Opponent';
        reason=loser+(reason==='Time out'?/*t:mine_timeout*/' timed out':/*t:mine_forfeit*/' forfeited');
      }
    }
    $('reason').textContent=reason+(won?' · +'+won+' streetcred':' · '+b.Turn+(b.Turn===1?/*t:mine_turn*/' turn':/*t:mine_turns*/' turns'));
    $('exit').textContent='Menu';
  } else $('exit').textContent=practice()?/*t:mine_end*/'End practice':/*t:mine_leave*/'Leave';
  refresh(true);
}
let lastStamp='';
function refresh(force=false){
  if(state?.Status!=='play')return;
  const can=canAct(), b=state.Board;
  const {ride,exit}=aim;
  const left=Math.max(0,Math.ceil(exit?.own?(exit.end-performance.now())/1000:state.Deadline-clock()));
  const seconds=ride?Math.ceil(Math.max(0,360-ride.tick)/60):0;
  const until=practice()?clock():Math.min(clock(),state.Deadline);
  const spent=b.Reason||practice()&&state.Actor===1?0:Math.max(0,until-state.Ready);
  const lava=Math.max(0,Math.ceil(suddenDeath-b.Played-spent));
  if(can&&aim.weapon===teleport&&aim.target>=0&&!lava&&aim.targetY>=b.Lava-5){
    pickLanding(aim.target,aim.pickY);
  }
  const stamp=[left,can,animation?.phase,b.Turn,seconds,ride?.attached,ride?.sent,canRehook(),exit?.own,disconnected,lava].join('/');
  if(!force&&lastStamp===stamp)return;
  lastStamp=stamp;
  chat.sync(state,!!animation,disconnected);
  const round=1+((animation?.before||b).Turn>>1);
  const timer=lava?Math.floor(lava/60)+':'+String(lava%60).padStart(2,'0'):'LAVA';
  $('round').textContent='R'+round+' · '+timer;
  $('round').title='Round '+round+(lava?' · '+timer+/*t:mine_to_lava*/' to sudden death':/*t:mine_sudden_death*/' · Sudden death');
  $('round').classList.toggle('danger',lava<=30);
  const other=state.Actor%2===state.You?/*t:mine_teammate*/'Teammate':/*t:mine_opponent_label*/'Opponent';
  $('clock').textContent=animation||b.Reason?'':practice()?/*t:mine_practice*/'Practice':left+'s';
  $('status').textContent=animation?animation.phase:b.Reason?/*t:mine_over*/'Game over':charge?/*t:mine_charging*/'Charging':can?/*t:mine_your_turn*/'Your turn · '+names[b.Active]:state.Actor===state.Seat?/*t:mine_ready*/'Get ready':state.Size>2?other+' · '+state.Players[state.Actor]:practice()?/*t:mine_cpu*/'CPU thinking…':/*t:mine_rival_turn*/'Rival’s turn';
  $('hint').textContent=animation||b.Reason?'':can?hints[aim.weapon]:lava<=30?/*t:mine_lava*/'Head for high ground!':'';
  $('fire').disabled=!can&&!charge;
  $('fire').textContent=charge?/*t:mine_release*/'Release':adjustable(aim.weapon)?/*t:mine_hold*/'Hold fire':/*t:mine_fire*/'Fire!';
  if(can&&aim.weapon===teleport){
    trigger.textContent=/*t:mine_warp*/'Warp';
    if(aim.miss)$('hint').textContent=/*t:mine_no_landing*/'No landing there. Pick an open ledge.';
    else if(aim.target>=0)$('hint').textContent=(touch?/*t:mine_tap_warp*/'Tap Warp':/*t:mine_warp_key*/'Space to teleport')+/*t:mine_warp_ends*/' · Ends your turn';
  }
  if(can&&targeted(aim.weapon)&&aim.target<0){
    trigger.disabled=true;
    trigger.textContent=/*t:mine_pick*/'Pick spot';
  }
  if(can&&aim.weapon===7)$('hint').textContent=(aim.approach===1?/*t:mine_from_left*/'From left':/*t:mine_from_right*/'From right')+/*t:mine_reverse*/' · Select Meteors again to reverse';
  if(charge)$('hint').textContent=touch?/*t:mine_release_touch*/'Release to fire':/*t:mine_release_hint*/'Release to fire · Esc cancels';
  if(can&&aim.weapon===4)$('hint').textContent=/*t:mine_fuse*/'%ss fuse · Select grenade again to change'.replace('%s',aim.fuse);
  const walk=exit?.own?state.Retreat:b;
  const x=exit?.x??aim.x;
  $('left').disabled=!ride&&(!(can||exit?.own)||x<=walk.Left);
  $('right').disabled=!ride&&(!(can||exit?.own)||x>=walk.Left+walk.Walk.length-1);
  const landings=state.Landings?.[aim.x-b.Left];
  $('jumpLeft').disabled=!can||!landings?.[0][0];
  $('jumpRight').disabled=!can||!landings?.[1][0];
  $('angle').disabled=!can;
  pad.forEach((button,j)=>{
    const count=j===rope?Number(!b.Jumped):j===teleport?Number(b.Teleported?.[state.You]===false):b.Ammo[state.You][j];
    const locked=overhead(j)&&b.Turn<+airTurn;
    button.disabled=!can||count===0||locked;
    button.setAttribute('aria-pressed',String(aim.weapon===j));
    if(overhead(j))button.title=locked?/*t:mine_locked*/'Available in round 4':hints[j];
    if(j&&j!==rope)button.querySelector('b').textContent=locked?'R4':count;
  });
  $('reel').hidden=!ride;
  $('walk').hidden=!!ride;
  if(ride){
    $('status').textContent=ride.attached?/*t:mine_rope_status*/'On rope · '+seconds+'s':canRehook()?/*t:mine_free_fall*/'Free fall · '+seconds+'s':/*t:mine_landing*/'Landing';
    $('hint').textContent=ride.attached?/*t:mine_swing_hint*/'← → swing · ↑ ↓ reel · '+(touch?/*t:mine_tap*/'Tap Release':/*t:mine_space*/'Space releases'):canRehook()?/*t:mine_auto_aim*/'Auto aim · '+(touch?/*t:mine_tap_hook*/'Tap Hook':/*t:mine_space_hook*/'Space hooks'):'';
    $('fire').disabled=ride.sent||(!ride.attached&&!canRehook());
    $('fire').textContent=ride.attached?/*t:mine_release*/'Release':/*t:mine_hook*/'Hook';
  }else if(exit){
    $('status').textContent=exit.own?/*t:mine_retreat*/'Retreat':state.Players[state.LastSeat]+/*t:mine_their_retreat*/' · Retreat';
    $('clock').textContent=exit.own?left+'s':'';
    $('hint').textContent=exit.own?/*t:mine_move*/'← → to move · '+(touch?/*t:mine_done_tap*/'Tap Done to finish':/*t:mine_done_key*/'Space ends the turn'):'';
    $('fire').disabled=!exit.own||exit.sent;
    $('fire').textContent=/*t:mine_done*/'Done';
  }else if(aim.weapon===rope){
    $('fire').textContent=/*t:mine_hook*/'Hook';
  }
  if(!b.Reason&&(disconnected||expired())){
    $('status').textContent=disconnected?/*t:mine_reconnect*/'Reconnecting…':/*t:mine_time_up*/'Time’s up';
    $('hint').textContent=disconnected&&!practice()?/*t:mine_clock*/'The turn clock keeps running.':'';
    $('fire').disabled=$('left').disabled=$('right').disabled=true;
  }
  if(landscape.matches)refreshDeck(can);
}

function refreshDeck(can){
  const {ride,exit,weapon,fuse}=aim;
  const phase=can?'aim':trigger.disabled?'watch':ride?'rope':exit?'retreat':'charge';
  const deck=$('controls');
  if(deck.dataset.phase!==phase){
    deck.dataset.phase=phase;
    if(!can)closeKit();
    if(phase==='watch'||charge)resetStick();
    stick.setAttribute('aria-label',ride?/*t:mine_stick_rope*/'Drag to swing and reel':exit?/*t:mine_stick_move*/'Drag sideways to walk':/*t:mine_stick*/'Drag sideways to walk, up or down to aim');
  }
  if(!can)return;
  if(armory.dataset.weapon!==String(weapon)){
    armory.dataset.weapon=weapon;
    const icon=armory.querySelector('canvas').getContext('2d');
    icon.clearRect(0,0,20,16);
    icon.drawImage(pad[weapon].querySelector('canvas'),0,0);
    armory.setAttribute('aria-label',pad[weapon].getAttribute('aria-label')+/*t:mine_change_weapon*/' · Change weapon');
  }
  const count=pad[weapon].querySelector('b')?.textContent||'';
  if(armory.querySelector('b').textContent!==count)armory.querySelector('b').textContent=count;
  if(weapon===4||weapon===7){
    const option=$('fuse');
    option.textContent=weapon===4?fuse+'s':aim.approach===1?'↘':'↙';
    option.setAttribute('aria-label',weapon===4?/*t:mine_change_fuse*/'Change grenade fuse':/*t:mine_reverse_meteors*/'Reverse meteor approach');
  }
}

// Keep the thumb targets stationary. Let the active miner and sight show
// through if either passes under the controls, including at full-map zoom.
function clearSight(){
  const deck=$('controls');
  if(deck.dataset.phase==='watch')return;
  const m=aim.weapon===teleport&&aim.target>=0?{x:aim.target,y:aim.targetY}:aim.ride||aim.exit||aim;
  const y=m.y??state.Board.Walk[m.x-state.Board.Left];
  const u=.5+((m.x-camera.left)*camera.zoom-240)/art.width;
  const v=((y-camera.top)*camera.zoom+15)/270;
  const side=tap?.sweep?'both':v<.4?'':u<.24?'left':u>.76?'right':v>.79?'center':'';
  if(deck.dataset.under!==side)deck.dataset.under=side;
}
function pickLanding(x,y){
  const b=state.Board;
  const spent=Math.max(1,Math.floor(clock())-state.Ready);
  const floor=landingAt(b,x,y,b.Played+spent>=+suddenDeath,aim.x);
  aim.miss=floor?null:{x,y};
  aim.target=floor?x:-1;
  aim.targetY=floor;
  aim.pickY=y;
}
function updateAim(){
  const pinpoint=targeted(aim.weapon);
  const grappling=aim.weapon===rope;
  if(grappling){
    aim.angle=clamp(aim.angle,1,179);
    const b=state.Board;
    aim.hook=hook(b,aim.ride?.x??aim.x,aim.ride?.y??b.Walk[aim.x-b.Left],aim.angle);
  }else aim.hook=null;
  $('angle').min=pinpoint?0:grappling?1:-90;
  $('angle').max=pinpoint?479:grappling?179:270;
  $('angle').value=pinpoint?(aim.miss?.x??(aim.target<0?240:aim.target)):aim.angle;
  $('degrees').textContent=pinpoint?(aim.target<0?'—':aim.target):aim.angle+'°';
  $('aimLabel').textContent=aim.weapon===teleport?/*t:mine_land*/'Land':pinpoint?/*t:mine_drop*/'Drop':/*t:mine_angle*/'Angle';
  meter(0);
  refresh(true);
}
function meter(value){
  $('power').value=value;
  $('strength').textContent=adjustable(aim.weapon)?value+'%':'Auto';
}
function startFire(source){
  if(disconnected||expired())return;
  if(aim?.exit?.own)return finishExit();
  if(aim?.ride){
    if(aim.ride.toggle()){
      tone(aim.ride.attached?370:650,aim.ride.attached?1300:220,.12);
      refresh(true);
    }
    return;
  }
  if(!canAct())return;
  if(targeted(aim.weapon)&&aim.target<0)return message(/*t:mine_pick_first*/'Pick a spot in the mine first.');
  pressed=0;
  if(aim.weapon===rope){
    if(!aim.hook)return message(/*t:mine_aim_high*/'Aim at a rock face or overhang.');
    const b=state.Board;
    aim.ride=new Swing(b,aim.x,b.Walk[aim.x-b.Left],aim.hook,aim.angle,aim.dir);
    aim.ride.start=performance.now();
    tone(370,1300,.12);tone(890,450,.08,.08);
    refresh(true);
    return;
  }
  if(!adjustable(aim.weapon))return fire(100);
  charge={source,start:performance.now()};
  meter(10);refresh(true);
}
function release(source){
  if(charge?.source!==source)return;
  const power=shotPower(performance.now()-charge.start);
  charge=null;
  fire(power);
}
function cancelInput(){
  pressed=0;
  held.clear();
  fireTouch=null;
  resetStick();
  closeKit();
  if(charge){
    charge=null;meter(0);refresh(true);
  }
}
function finishExit(){
  const e=aim.exit;
  if(e.sent||clock()<state.Retreat.At)return;
  pressed=0;e.sent=true;
  send('retreat',{x:e.x});
  refresh(true);
}
function travel(now){
  const {ride,exit}=aim;
  if(ride&&!ride.sent){
    const axis=(a,b)=>Number(held.has(a))-Number(held.has(b));
    const tick=Math.floor((now-ride.start)*.06);
    while(ride.tick<tick){
      if(ride.step(grip?.x||axis('Right','Left'),grip?.y||axis('Down','Up'))){
        ride.sent=true;
        const {dx,dy}=ride.initialHook;
        const params={x:aim.x,dx,dy,keys:ride.keys};
        if(ride.casts.length)params.casts=JSON.stringify(ride.casts);
        send('rope',params);
        break;
      }
    }
    aim.angle=ride.angle;
    aim.dir=ride.dir;
    $('angle').value=aim.angle;
    $('degrees').textContent=aim.angle+'°';
    aim.hook=ride.canCast?hook(state.Board,ride.x,ride.y,aim.angle):null;
  }
  if(!exit||exit.sent)return;
  if(exit.path){
    // The animation can finish and create this path within the current frame.
    const step=Math.max(0,Math.floor((now-exit.start)*.06));
    if(step>=exit.path.length){prepare();display();return;}
    aim.dir=Math.sign(exit.path[step][0]-exit.x)||aim.dir;
    [exit.x,exit.y]=exit.path[step];aim.walk=step;
  }else if(exit.own){
    if(now>=exit.end)finishExit();
  }else if(clock()>=state.Ready){prepare();display();}
}
function fire(power){
  if(!canAct())return;
  const {x,angle,weapon,target}=aim;
  meter(adjustable(weapon)?power:0);
  const params={x,angle,power,weapon,target:targeted(weapon)?target:0};
  if(weapon===teleport)params.targetY=aim.targetY;
  if(weapon===7)params.approach=aim.approach;
  if(weapon===4)params.fuse=aim.fuse;
  send('fire',params);
  refresh(true);
}
function jump(dir){
  if(!canAct()||$(dir<0?'jumpLeft':'jumpRight').disabled)return;
  if(aim.weapon===rope||aim.weapon===teleport)choose(0);
  pressed=0;
  aim.peek=0;
  send('jump',{x:aim.x,dir});
}
function move(dir) {
  if(disconnected||expired())return;
  const e=aim?.exit;
  if(e?.own&&!e.sent){
    const {Left,Walk}=state.Retreat;
    if(Walk[e.x+dir-Left]==null)return;
    e.x+=dir;e.y=Walk[e.x-Left];aim.dir=dir;
    if(aim.walk++%5===0)footstep();
    refresh(true);return;
  }
  if(!canAct())return;
  const b=state.Board;
  const x=clamp(aim.x+dir,b.Left,b.Right);
  if(aim.dir!==dir){
    aim.dir=dir;aim.angle=180-aim.angle;
    updateAim();
  }
  if(x===aim.x)return;
  aim.x=x;
  if(aim.weapon===teleport&&aim.target===x)pickLanding(x,aim.pickY);
  if(aim.walk++%5===0)footstep();
  if(aim.weapon===rope)updateAim();else refresh(true);
}
function choose(i){
  if(!canAct()||fireTouch||pad[i].disabled)return;
  closeKit();
  if(i===4&&aim.weapon===4)aim.fuse=aim.fuse%3+1;
  if(i===7&&aim.weapon===7)aim.approach*=-1;
  if(i!==aim.weapon){
    aim.target=-1;aim.miss=null;aim.pickY=0;
  }
  aim.weapon=i;
  if(i===rope)aim.angle=aim.dir===1?65:115;
  tone(430+i*100,820,.09);
  updateAim();
}
function setAngle(degrees){
  aim.angle=degrees;
  if(degrees!==90)aim.dir=degrees>90?-1:1;
}
$('angle').oninput=e=>{
  if(!canAct())return;
  if(aim.weapon===teleport)pickLanding(+e.target.value,aim.pickY);
  else if(overhead(aim.weapon))aim.target=+e.target.value;
  else setAngle(+e.target.value);
  updateAim();
};
pad.forEach((button,i)=>{
  paintWeapon(button.querySelector('canvas'),i);
  button.title=button.getAttribute('aria-keyshortcuts')+' · '+hints[i];
  button.onpointerenter=e=>{if(e.pointerType==='mouse'&&canAct()&&!button.disabled)$('hint').textContent=hints[i];};
  button.onpointerleave=()=>{if(canAct())refresh(true);};
  button.onclick=()=>choose(i);
});
function closeKit(){
  if(armory.getAttribute('aria-expanded')==='true')armory.setAttribute('aria-expanded','false');
}
armory.onclick=()=>{
  if(!canAct()||fireTouch)return;
  resetStick();
  armory.setAttribute('aria-expanded','true');
};
$('closeWeapons').onclick=closeKit;
$('fuse').onclick=()=>choose(aim.weapon);

// Keep the stick separate from keyboard state.
function resetStick(){
  if(!grip)return;
  grip=null;
  stick.firstElementChild.style.transform='';
}
function dragStick(e){
  if(grip?.id!==e.pointerId)return;
  let dx=e.clientX-grip.cx,dy=e.clientY-grip.cy;
  if(aim.exit)dy=0;
  else if(!aim.ride)[dx,dy]=stickOffset(dx,dy,grip);
  const distance=Math.hypot(dx,dy),radius=grip.r;
  const scale=radius/Math.max(radius,distance);
  stick.firstElementChild.style.transform='translate('+dx*scale+'px,'+dy*scale+'px)';
  const axis=v=>Math.abs(v)>radius*.3?Math.sign(v):0;
  const x=axis(dx),y=axis(dy);
  if(x&&x!==grip.x)nextStep=performance.now();
  if(y&&y!==grip.y)nextAim=performance.now();
  grip.x=x;grip.y=y;
  grip.fine=distance<radius*.68;
}
stick.onpointerdown=e=>{
  if(grip||e.button!==0)return;
  const r=stick.getBoundingClientRect();
  stick.setPointerCapture(e.pointerId);
  grip={id:e.pointerId,cx:r.left+r.width/2,cy:r.top+r.height/2,r:r.width*.31};
  dragStick(e);
};
stick.onpointermove=dragStick;
stick.onpointercancel=stick.onlostpointercapture=stick.onpointerup=e=>{
  if(grip?.id===e.pointerId)resetStick();
};

// A touch on a fixed-power weapon, Hook or Done commits on release.
// Sliding well clear of the button cancels even a fully charged shot.
function offFire(e){
  const r=fireTouch.rect;
  return e.clientX<r.left-34||e.clientX>r.right+34||e.clientY<r.top-34||e.clientY>r.bottom+34;
}
trigger.onpointerdown=e=>{
  if(e.button!==0||trigger.disabled||charge||fireTouch||armory.getAttribute('aria-expanded')==='true')return;
  trigger.setPointerCapture(e.pointerId);
  if(landscape.matches){
    fireTouch={id:e.pointerId,rect:trigger.getBoundingClientRect(),phase:$('controls').dataset.phase};
    resetStick();
    if(aim.ride||aim.exit||!adjustable(aim.weapon))return;
  }
  startFire(e.pointerId);
};
trigger.onpointermove=e=>{
  if(fireTouch?.id===e.pointerId&&offFire(e))cancelInput();
};
trigger.onpointerup=e=>{
  if(fireTouch?.id===e.pointerId){
    if(offFire(e))return cancelInput();
    if(fireTouch.phase!==$('controls').dataset.phase&&!charge)return cancelInput();
    fireTouch=null;
    if(!charge&&!trigger.disabled)return startFire(e.pointerId);
  }
  release(e.pointerId);
};
trigger.onpointercancel=trigger.onlostpointercapture=e=>{
  if(charge?.source===e.pointerId||fireTouch?.id===e.pointerId)cancelInput();
};
trigger.oncontextmenu=e=>e.preventDefault();
trigger.onclick=e=>{if(!e.detail){startFire('click');release('click');}};
$('practice').onclick=()=>send('practice');
$('cancel').onclick=()=>send('cancel');
$('again').onclick=()=>send('dismiss');
$('exit').onclick=()=>{
  cancelInput();
  if(state.Board.Reason)return send('dismiss');
  $('warning').textContent=practice()?/*t:mine_quit_practice*/'This practice game will end.':state.Size>2?/*t:mine_quit_team*/'Leave your team? You will lose your seat and any prize.':/*t:mine_quit_duel*/'Leaving forfeits the duel. Your entry fee won’t be returned.';
  $('confirm').returnValue='';
  $('confirm').showModal();
};
$('confirm').onclose=()=>{if($('confirm').returnValue==='yes')send('leave');};

// One step on press, then a short pause and a time-based rate. Ignore OS
// autorepeat. Limit catch-up after a stall so a tab switch can't move us.
let nextStep=0,nextAim=0;
function turnBarrel(delta){
  if(aim.weapon===teleport)pickLanding(clamp((aim.miss?.x??(aim.target<0?240:aim.target))+delta,0,479),aim.pickY);
  else if(overhead(aim.weapon))aim.target=clamp((aim.target<0?240:aim.target)+delta,0,479);
  else aim.angle=aim.dir===1?clamp(aim.angle+delta,-90,90):clamp(aim.angle-delta,90,270);
  updateAim();
}
function repeatControls(now){
  if(aim.ride||(!canAct()&&!aim.exit?.own))return;
  const dir=grip?.x||pressed||Number(held.has('Right'))-Number(held.has('Left'));
  if(dir&&now>=nextStep){
    nextStep=Math.max(now-60,nextStep);
    do {move(dir);nextStep+=grip?.fine?100:40;} while(now>=nextStep);
  }
  const delta=grip?.y?-grip.y:Number(held.has('Up'))-Number(held.has('Down'));
  if(delta&&canAct()&&now>=nextAim){
    const period=(targeted(aim.weapon)?6:18)*(grip?.fine?4:1);
    const n=1+Math.floor(Math.min(now-nextAim,60)/period);
    nextAim=Math.max(now-60,nextAim)+n*period;
    turnBarrel(n*delta);
  }
}
for(const button of $('reel').querySelectorAll('button')){
  const key=button.dataset.key;
  button.onpointerdown=e=>{
    button.setPointerCapture(e.pointerId);
    held.add(key);
  };
  button.onpointerup=button.onpointercancel=button.onlostpointercapture=()=>held.delete(key);
}
for(const dir of [-1,1]){
  const leap=$(dir<0?'jumpLeft':'jumpRight');
  leap.onclick=()=>jump(dir);
  leap.onpointerenter=()=>{if(canAct())aim.peek=dir;};
  leap.onpointerleave=()=>{if(aim)aim.peek=0;};
  const button=$(dir<0?'left':'right');
  button.onpointerdown=e=>{
    button.setPointerCapture(e.pointerId);
    move(dir);pressed=dir;nextStep=performance.now()+150;
  };
  button.onlostpointercapture=button.onpointercancel=button.onpointerup=()=>{pressed=0;};
  button.onclick=e=>{if(!e.detail)move(dir);};
}
document.addEventListener('keydown',e=>{
  if(e.isComposing||e.target.closest?.('#chat,#chatOpen')||performance.now()<chat.ignoreKeysUntil)return;
  if(state?.Status!=='play'||e.metaKey||e.ctrlKey||e.altKey||document.querySelector('dialog[open]'))return;
  const k=e.key;
  if(k==='Escape'){cancelInput();if(aim?.ride){if(aim.ride.attached)startFire('key');}else if(aim?.weapon===rope||aim?.weapon===teleport){choose(0);}}
  else if(k==='Home')resumeCamera();
  else if(k==='0')zoom(1);
  else if(k===' '){if(!e.repeat)startFire('key');}
  else if(k.startsWith('Arrow')){
    e.preventDefault();
    if(e.repeat)return;
    const key=k.slice(5),walk=key==='Left'||key==='Right';
    if(aim?.ride)held.add(key);
    else if(walk&&(aim?.exit?.own||canAct())){
      held.add(key);move(key==='Right'?1:-1);nextStep=performance.now()+150;
    }else if(!walk&&canAct()){
      held.add(key);turnBarrel(key==='Up'?1:-1);nextAim=performance.now()+150;
    }
    return;
  }
  else if(!canAct())return;
  else if(k==='Enter'||k==='Backspace'){
    if(!e.repeat)jump(k==='Enter'?aim.dir:-aim.dir);
  }else if(/^[qe]$/i.test(k)){if(!e.repeat)jump(k.toLowerCase()==='q'?-1:1);}
  else if(/^F?[1-9]$/.test(k)){if(!e.repeat)choose(+k.at(-1)-1);}
  else if(k.toLowerCase()==='r'){if(!e.repeat)choose(rope);}
  else if(k.toLowerCase()==='t'){if(!e.repeat)choose(teleport);}
  else return;
  e.preventDefault();
});
document.addEventListener('keyup',e=>{
  if(e.key.startsWith('Arrow'))held.delete(e.key.slice(5));
  if(e.key===' '&&charge?.source==='key'){e.preventDefault();release('key');}
});

// Panning or zooming takes over for the rest of the turn, including jumps.
let manual=false;
function frameCamera(ms,aim,focus){
  if(manual||tap||pinch)return;
  const a=animation,b=a?.before||state.Board;
  if(reduced.matches){
    if(!camera.fitted)camera.scale(1);
  }else if(aim.exit){
    camera.glide(aim.exit.x,aim.exit.y-12,1.65,ms);
  }else if(aim.ride?.attached||a?.anchor){
    const ride=aim.ride;
    const [x,y]=ride?[ride.x,ride.y]:a.position;
    const [u,v]=ride?.hook.anchor??a.anchor;
    camera.glide((x+u)/2,(y+v)/2,Math.max(1,Math.min(1.55,240/(Math.abs(y-v)+54))),ms);
  }else if(aim.ride){
    camera.glide(aim.ride.x,aim.ride.y-12,1.55,ms);
  }else if(a&&a.shot.Weapon===teleport&&a.frame>=-a.hold&&a.frame<a.shot.Frames/2){
    camera.glide(240,120,1,ms);
  }else if(a&&a.frame>=0){
    camera.action(a.shot,a.frame,state.Board,ms);
  }else if(b.Reason||(!a&&(targeted(aim.weapon)||aim.weapon===rope))||
           (a&&!a.shot.Jump&&overhead(a.shot.Weapon)&&a.frame>=-a.hold)){
    // See every drop column before an overhead strike.
    camera.glide(240,120,1,ms);
  }else{
    const x=a?.position?.[0]??aim.x;
    const y=a?.position?.[1]??b.Walk[x-b.Left];
    if(a)camera.glide(x,y-12,1.55,ms,76);
    else camera.aim(b,x,y,aim.dir,ms,focus);
  }
}
function cameraControls(){
  const fitted=camera.fitted;
  world.classList.toggle('zoomed',!fitted);
  const fit=$('fit');
  fit.hidden=fitted&&(!manual||reduced.matches);
  fit.textContent=fitted?'Auto':/*t:mine_fit*/'Fit';
  fit.title=fitted?/*t:mine_auto*/'Follow the action (Home)':/*t:mine_fit_title*/'Show the whole mine (0)';
}
function resumeCamera(){
  manual=false;
  cameraControls();
}
function zoom(z,x,y,anchor){
  const fitted=camera.fitted;
  // An explicit Fit has no pointer anchor and always recentres the map.
  camera.scale(z,x,y,landscape.matches&&x!==undefined,anchor);
  if(!manual||fitted!==camera.fitted){
    manual=true;
    cameraControls();
  }
}
$('fit').onclick=()=>camera.fitted?resumeCamera():zoom(1);
function pointer(e){
  const r=world.getBoundingClientRect();
  return [240+((e.clientX-r.left)/r.width-.5)*art.width,(e.clientY-r.top)*270/r.height-15];
}
function point(u,v){
  if(!canAct())return;
  const [x,y]=camera.point(u,v);
  if(aim.weapon===teleport){
    pickLanding(Math.round(x),Math.round(y));
  }else if(overhead(aim.weapon)){
    const target=clamp(Math.round(x),0,479);
    if(target===aim.target)return;
    aim.target=target;
  }
  else{
    const dx=x-(aim.ride?.x??aim.x),dy=(aim.ride?.y??state.Board.Walk[aim.x-state.Board.Left])-4-y;
    const a=Math.round(Math.atan2(dy,dx)*180/Math.PI);
    setAngle(a< -90?a+360:a);
  }
  updateAim();
}
world.addEventListener('wheel',e=>{
  if(state?.Status!=='play'||e.ctrlKey||e.metaKey||!e.deltaY||document.querySelector('dialog[open]'))return;
  e.preventDefault();
  const amount=e.deltaY*(e.deltaMode===1?16:e.deltaMode===2?240:1);
  zoom(camera.zoom*Math.exp(-amount*.0025),...pointer(e));
},{passive:false});

// Measure a pinch from its initial span and map coordinate. The two
// fingers move in separate events, so incremental clamping at 1x or 4x
// would turn even a parallel two-finger pan into an unintended zoom.
const pointers=new Map();
let tap,pinch;
function span(){
  const [[x,y],[u,v]]=pointers.values();
  return [(x+u)/2,(y+v)/2,Math.max(1,Math.hypot(u-x,v-y))];
}
world.onpointerdown=e=>{
  if(state?.Status!=='play'||e.button!==0||pointers.size>=2)return;
  world.setPointerCapture(e.pointerId);
  pointers.set(e.pointerId,pointer(e));
  tap=pointers.size===1&&canAct()&&!(landscape.matches&&e.shiftKey)?{x:e.clientX,y:e.clientY,aim}:null;
  if(pointers.size===2){
    const [x,y,d]=span();
    pinch={anchor:camera.point(x,y),distance:d,zoom:camera.zoom};
  }
};
world.onpointermove=e=>{
  const old=pointers.get(e.pointerId);
  if(!old)return;
  if(tap&&!tap.sweep&&Math.hypot(e.clientX-tap.x,e.clientY-tap.y)<(landscape.matches?9:4))return;
  const pos=pointer(e);
  pointers.set(e.pointerId,pos);
  // Keep one-finger aiming at 1x. Two fingers can pan at every zoom.
  if(tap&&tap.aim===aim&&landscape.matches&&camera.zoom===1){
    tap.sweep=true;
    point(...pos);
    return;
  }
  tap=null;
  if(pointers.size===2){
    const [x,y,d]=span();
    // Keep a parallel drag at exactly 1x despite finger and rounding noise.
    const ratio=d/pinch.distance;
    const panOnly=landscape.matches&&Math.abs(ratio-1)<.03;
    zoom(panOnly?pinch.zoom:pinch.zoom*ratio,x,y,pinch.anchor);
  }else{
    if(camera.zoom===1&&!landscape.matches)return;
    const fitted=camera.fitted;
    camera.pan(pos[0]-old[0],pos[1]-old[1],landscape.matches);
    manual=true;
    if(fitted!==camera.fitted)cameraControls();
  }
};
world.onpointerup=world.onpointercancel=world.onlostpointercapture=e=>{
  if(!pointers.delete(e.pointerId))return;
  if(e.type==='pointerup'&&tap&&tap.aim===aim)point(...pointer(e));
  tap=pinch=null;
};
function interruptGestures(){
  cancelInput();pointers.clear();tap=pinch=null;
}
function layout(){
  interruptGestures();
  document.body.classList.toggle('pilot',landscape.matches);
  if(!landscape.matches&&camera.outside){
    camera.place(camera.left,camera.top);
    cameraControls();
  }
  refresh(true);
}
layout();
landscape.addEventListener('change',layout);
window.addEventListener('blur',interruptGestures);
window.addEventListener('offline',interrupt);
window.addEventListener('online',()=>{if(!busy)schedule(0);});
document.addEventListener('visibilitychange',()=>{
  interruptGestures();
  live.sync(state,state&&clock());
  refresh(true);
  if(!document.hidden&&!busy&&state?.Status!=='waiting')schedule(0);
});
let previous=0;
function draw(now){
  requestAnimationFrame(draw);
  const ms=now-previous;
  if(ms<(animation||charge||grip||pressed||held.size||aim?.ride||aim?.exit||camera.moving?13:30))return;
  previous=now;
  const t=reduced.matches?0:now/1000;
  if(state?.Status!=='play'){art.menu(t);return;}
  if(expired()&&(charge||fireTouch||grip||aim.ride||held.size||pressed)){
    aim.ride=null;
    cancelInput();
  }
  if(animation)animate(animation,now);
  else if(grip||held.size||pressed)repeatControls(now);
  if(!animation&&!disconnected&&!expired())travel(now);
  const fitted=camera.fitted;
  const power=charge?shotPower(now-charge.start):0;
  const sending=!animation&&!disconnected&&(aim.exit?aim.exit.own:myTurn());
  if(sending)live.transmit(now,aim,power);
  const remote=!sending&&!animation&&live.sample(now,aim);
  if(remote?.weapon===rope&&!remote.ride&&!remote.exit){
    const b=state.Board;
    remote.hook=hook(b,remote.x,b.Walk[remote.x-b.Left],remote.angle);
  }
  const pose=remote||aim;
  // Give control back immediately, including when watching a live rival.
  if(aim.focusUntil&&(now>=aim.focusUntil||manual||tap||pinch||animation||reduced.matches||
     charge||pose.power||pose.weapon||pose.angle!==aim.startAngle||pose.x!==state.Board.Miners[state.Board.Active].X))
    aim.focusUntil=0;
  frameCamera(ms,pose,!!aim.focusUntil);
  if(fitted!==camera.fitted)cameraControls();
  refresh();
  if(landscape.matches)clearSight();
  if(power&&power!==$('power').value){
    if(Math.floor(power/10)>Math.floor($('power').value/10))
      tone(180+power*4,260+power*4,.09,0,.026,'triangle');
    meter(power);
  }
  aim.striding=!!(grip?.x||pressed)||held.has('Left')||held.has('Right');
  art.play(t,state,remote||aim,animation,camera,myTurn()||!!remote,remote?.power??power);
}
// Only the lobby needs to wait for the initial seat lookup.
send('poll').finally(()=>$('menu').classList.remove('loading'));
requestAnimationFrame(draw);
