// The motion stream carries a cursor only. Read text through the same
// seat and turn check as writes, including when catching up after a turn.
const $=id=>document.getElementById(id);
const panel=$('chat'),log=$('chatLog'),input=$('chatText'),form=$('chatForm');
const toggle=$('chatOpen'),toast=$('chatToast'),count=$('chatCount');
const compact=matchMedia('(max-width:970px),(max-height:610px),(pointer:coarse) and (max-width:1180px)');

export class MatchChat {
  constructor(csrf,clock,live){
    this.csrf=csrf;
    this.clock=clock;
    this.live=live;
    this.ignoreKeysUntil=0;
    toggle.onclick=()=>this.drawer(true);
    $('chatClose').onclick=()=>this.drawer(false);
    panel.onkeydown=e=>{
      if(e.key==='Escape'&&!e.isComposing){
        if(this.open)this.drawer(false);
        else input.blur();
      }
    };
    document.addEventListener('pointerdown',e=>{
      if(this.open&&!panel.contains(e.target))this.drawer(false);
    },true);
    compact.addEventListener('change',()=>this.layout());
    window.visualViewport?.addEventListener('resize',()=>this.viewport());
    window.visualViewport?.addEventListener('scroll',()=>this.viewport());
    // HTML maxlength counts UTF-16 units. Match Go's code point limit
    // even for a line of emoji, without disrupting an IME composition.
    input.oninput=e=>{
      if(e.isComposing)return;
      if(input.value.length>160)input.value=Array.from(input.value).slice(0,160).join('');
      this.error('');
      this.button();
    };
    form.onsubmit=e=>{
      e.preventDefault();
      if(this.allowed()&&!this.sending&&input.value.trim())this.request(input.value);
    };
  }
  reset(){
    if(!this.id)return;
    clearTimeout(this.timer);
    clearTimeout(this.retry);
    clearTimeout(this.peek);
    this.reading?.abort();
    this.sending?.abort();
    this.reading=this.sending=this.state=this.id=this.avatars=null;
    this.seq=this.wanted=this.unread=this.nextRead=0;
    this.locked=this.seconds=null;
    this.drawer(false);
    log.replaceChildren();
    input.value=count.textContent='';
    toast.firstChild.textContent=toast.lastChild.textContent='';
    count.hidden=$('chatEmpty').hidden=true;
    this.error('');
    document.body.classList.remove('withChat');
  }
  sync(state,animating,disconnected){
    if(state.Practice||state.ChatSeq<0||state.Out&(1<<state.Seat)||state.Board.Reason&&!(state.ChatUntil>this.clock())){
      this.reset();
      return;
    }
    const fresh=this.id!==state.ID;
    if(fresh){
      this.reset();
      this.id=state.ID;
      this.wanted=this.seq=this.unread=this.nextRead=0;
      const mode=state.Size>2?'teams':'duel',empty=$('chatEmpty');
      empty.textContent=empty.dataset[mode];
      empty.hidden=false;
      input.placeholder=input.dataset[mode];
      input.setAttribute('aria-label',input.placeholder);
      this.layout();
    }
    this.state=state;
    const end=state.Board.Reason&&!animating;
    const actor=state.Last&&this.clock()<state.Ready?state.LastSeat:state.Actor;
    const locked=disconnected||!end&&(actor===state.Seat||animating&&state.LastSeat===state.Seat);
    if(locked!==this.locked||this.disconnected!==disconnected){
      this.disconnected=disconnected;
      this.locked=locked;
      this.skipPeek=true;
      if(locked){
        // A trailing Space or Enter while the field loses focus must
        // never launch a rocket or jump the instant control changes.
        if(document.activeElement===input)this.ignoreKeysUntil=performance.now()+500;
        this.drawer(false);
        this.error('');
      }
      panel.classList.toggle('paused',locked);
      log.inert=locked;
      form.hidden=input.disabled=locked;
      $('chatPaused').hidden=!locked;
      $('chatPaused').lastElementChild.textContent=disconnected?/*t:mine_reconnect*/'Reconnecting…':
        input.value?/*t:mine_chat_draft*/'Your turn · Draft kept':/*t:mine_chat_paused*/'Chat paused for your turn';
      this.button();
      this.visibility();
    }
    if(fresh||!!end!==this.ended){
      this.ended=!!end;
      $('chatPolicy').textContent=end?/*t:mine_chat_countdown*/'Auto-delete in':/*t:mine_chat_policy*/'Deleted 2 min after the match';
      for(const clock of document.querySelectorAll('.chatClock'))clock.hidden=!end;
      if(end)this.countdown();
    }
    this.hint(state.ChatSeq||0);
    if(this.allowed()&&this.wanted===this.seq)this.skipPeek=false;
  }
  countdown(){
    const remaining=this.state.ChatUntil-this.clock();
    const left=Math.ceil(remaining);
    if(left<=0){
      this.live.sync(null);
      this.reset();
      return;
    }
    if(left!==this.seconds){
      this.seconds=left;
      for(const clock of document.querySelectorAll('.chatClock')){
        clock.textContent=Math.floor(left/60)+':'+String(left%60).padStart(2,'0');
      }
      // The board stops polling on the result screen. Cover proxies
      // which buffer the stream without keeping the turn API alive.
      if(left%4===0&&!this.live.connected&&this.allowed()&&!this.reading)this.request();
    }
    this.timer=setTimeout(()=>this.countdown(),Math.ceil((remaining-left+1)*1000));
  }
  layout(){
    if(!this.id)return;
    document.body.classList.toggle('withChat',!compact.matches);
    // Keep a fixed phone drawer outside the game's size container.
    (compact.matches?document.body:document.querySelector('main')).append(panel);
    this.drawer(false);
  }
  drawer(open){
    this.open=open;
    if(!open)input.blur();
    document.body.classList.toggle('chatting',open);
    toggle.setAttribute('aria-expanded',String(open));
    this.visibility();
    if(open)this.viewport();
  }
  viewport(){
    if(!this.open)return;
    const v=window.visualViewport;
    panel.style.setProperty('--bottom',Math.max(0,v?innerHeight-v.height-v.offsetTop:0)+'px');
    panel.style.setProperty('--visible',(v?.height||innerHeight)+'px');
    log.scrollTop=log.scrollHeight;
  }
  visibility(){
    panel.hidden=!this.id||compact.matches&&!this.open;
    toggle.hidden=!this.id||!compact.matches||this.open||this.locked;
    toast.hidden=true;
    if(!panel.hidden){
      log.scrollTop=log.scrollHeight;
      this.unread=0;
      count.hidden=true;
    }
  }
  allowed(){
    return this.id&&!this.locked&&!document.hidden&&(!this.state.ChatUntil||this.clock()<this.state.ChatUntil);
  }
  button(){
    form.querySelector('button').disabled=!!this.sending||this.locked||!input.value.trim();
  }
  error(text){
    $('chatError').textContent=text;
    $('chatError').hidden=!text;
  }
  hint(seq){
    if(!this.id)return;
    this.wanted=Math.max(this.wanted,seq);
    if(!this.allowed()||this.reading||this.sending||this.wanted<=this.seq)return;
    clearTimeout(this.retry);
    const wait=this.nextRead-performance.now();
    if(wait>0)this.retry=setTimeout(()=>this.hint(0),wait);
    else this.request();
  }
  async request(text){
    const slot=text?'sending':'reading';
    const controller=this[slot]=new AbortController();
    const timeout=setTimeout(()=>controller.abort(),6000);
    this.button();
    const body=new URLSearchParams({csrf:this.csrf,id:this.id,after:this.seq});
    if(text)body.set('text',text);
    else this.nextRead=performance.now()+500;
    try{
      const res=await fetch('/miniere/chat',{method:'POST',body,signal:controller.signal});
      if(!res.ok)throw Error();
      const page=await res.json();
      if(this[slot]!==controller)return;
      if(page.Status==='ok'){
        if(text&&input.value===text)input.value='';
        if(text)this.error('');
        if(this.allowed()&&page.Seq>this.seq)this.append(page);
        this.wanted=Math.max(page.Seq,this.wanted);
      }else{
        this.nextRead=performance.now()+1500;
        if(text&&!this.locked)this.error(page.Status==='slow'?/*t:mine_chat_slow*/'Wait a few seconds.':page.Status==='paused'?/*t:mine_chat_draft*/'Your turn · Draft kept':/*t:mine_chat_closed*/'Chat closed.');
      }
    }catch{
      if(this[slot]!==controller)return;
      this.nextRead=performance.now()+3000;
      if(text)this.error(/*t:mine_chat_delivery*/'Could not confirm delivery. Check the chat.');
    }finally{
      clearTimeout(timeout);
      if(this[slot]===controller){
        this[slot]=null;
        this.button();
        this.hint(0);
      }
    }
  }
  append({Seq,Lines,Avatars}){
    // Only the server's generated pixel art is SVG. Treat all player
    // names and messages as literal text, never markup or Markdown.
    if(Avatars)this.avatars=Avatars.map(svg=>{
      const t=document.createElement('template');
      t.innerHTML=svg;
      return t.content.firstElementChild;
    });
    const follow=log.scrollHeight-log.scrollTop-log.clientHeight<40;
    let latest;
    for(const [seat,text] of Lines.slice(Math.max(0,this.seq+Lines.length-Seq))){
      const row=document.createElement('div'),name=document.createElement('b'),msg=document.createElement('span');
      const own=seat===this.state.Seat;
      row.className=seat%2?'chatBlue':'chatGold';
      name.textContent=this.state.Players[seat];
      if(own){
        const you=document.createElement('small');
        you.textContent=/*t:mine_you*/' (you)';
        name.append(you);
      }
      msg.textContent=text;
      row.append(this.avatars[seat].cloneNode(true),name,msg);
      log.append(row);
      if(log.childElementCount>100)log.firstElementChild.remove();
      if(!own&&panel.hidden){
        this.unread++;
        latest=row;
      }
    }
    this.seq=Seq;
    $('chatEmpty').hidden=true;
    if(follow)log.scrollTop=log.scrollHeight;
    if(latest){
      count.textContent=this.unread>99?'99+':this.unread;
      count.hidden=false;
      if(!this.skipPeek&&!toggle.hidden){
        toast.className=latest.className;
        toast.firstChild.textContent=latest.querySelector('b').textContent;
        toast.lastChild.textContent=latest.lastChild.textContent;
        toast.hidden=false;
        clearTimeout(this.peek);
        this.peek=setTimeout(()=>toast.hidden=true,1000);
      }
    }
    this.skipPeek=false;
  }
}
