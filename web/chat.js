// Relative imports don't inherit the entry module's release query.
const version = new URL(import.meta.url).search;
const [{mentions}, {banVotes}, {chatImages}] = await Promise.all([
  import('./chat-mentions.js'+version),
  import('./chat-ban.js'+version),
  import('./chat-images.js'+version)
]);

// A single in-flight sync keeps history, reactions and sends in cursor order.
// No transcript or draft is written to client storage.
const $ = id => document.getElementById(id);
const room = $('chat'), log = $('log'), draft = $('draft'), picker = $('picker');
const includedChars = Number(draft.dataset.includedChars);
const reactions = ['love','fun','insightful','thanks','wtf','sad'];
const rows = new Map(), muted = new Set();
const me=$('self').querySelector('span').textContent;
const moderator=room.hasAttribute('data-moderator');
let passUntil=0, participating;
const passInfo=$('pass-note').textContent;
let cursor = '', older = '', revision = '', offset = 0;
let news, selected, timer, stopped = false, busy = false;
const replies=mentions({rows,earlier,muted,clock:()=>Date.now()+offset,resize:()=>keep(resize),
  load:()=>{if (replies.needHistory(older)) schedule(0);}
});
const ballot=banVotes({rows,muted,enqueue,closePicker,replies,clock:()=>Date.now()+offset});

const images=chatImages({keep,error,canAttach:()=>participating && !$('send').disabled});
const imageLabel=/*t:chat_image_marker*/'[image]';
function transcript(line) {
  return [line.Text,line.Width && imageLabel].filter(Boolean).join(' ');
}

// The log and picker both clip overflow, so draw their hints outside them.
const hint=$('chat-tip');
for (const el of room.querySelectorAll('.coin[title]')) {
  el.dataset.hint=el.title;
  el.removeAttribute('title');
}
let hintTimer;
function hideHint() {
  clearTimeout(hintTimer);
  hint.hidden=true;
}
function showHint(e) {
  const el=e.target.closest('[data-hint]');
  if (!el || (e.type==='pointerover' ? e.pointerType!=='mouse' : !el.matches(':focus-visible'))) return;
  hideHint();
  hintTimer=setTimeout(()=>{
    if (!el.dataset.hint || !el.getClientRects().length || el.getAttribute('aria-expanded')==='true') return;
    const r=el.getBoundingClientRect();
    hint.textContent=el.dataset.hint;
    hint.hidden=false;
    hint.style.left=Math.max(6,Math.min(innerWidth-hint.offsetWidth-6,(r.left+r.right-hint.offsetWidth)/2))+'px';
    const above=r.top-hint.offsetHeight-5;
    hint.style.top=(above>4?above:r.bottom+5)+'px';
  },300);
}
document.addEventListener('pointerover',showHint);
document.addEventListener('focusin',showHint);
for (const type of ['pointerout','focusout','pointerdown','keydown','scroll']) document.addEventListener(type,hideHint,true);
window.addEventListener('resize',hideHint);
function settingOn(key) {
  try {return localStorage.getItem(key)!=='off';} catch {return true;}
}
function setNews(on) {
  news=on;
  $('ann').setAttribute('aria-checked',on);
  $('ann').dataset.tip=on?/*t:chat_hide_news*/'Hide news from home notices':/*t:chat_show_news*/'Show news from home notices';
}
setNews(settingOn('chat-news'));

// A soft, short bell. Never queue tones on a suspended audio context.
const sound=$('mention-sound');
let audio, live=false;
function setSound(on) {
  sound.setAttribute('aria-checked',on);
  sound.dataset.tip=on?/*t:chat_quiet*/'Mute mention sound':/*t:chat_sound*/'Enable mention sound';
}
setSound(settingOn('chat-sound'));
function soundOn() {return sound.getAttribute('aria-checked')==='true';}
function unlock() {
  if (!soundOn()) return;
  try {
    audio ??= new AudioContext();
    if (audio.state!=='running') audio.resume().catch(()=>{});
  } catch {} // Chat stays usable without audio support.
}
window.addEventListener('pointerup',unlock,{once:true});
window.addEventListener('keydown',unlock,{once:true});
sound.onclick=()=>{
  const on=!soundOn();
  setSound(on);
  try {localStorage.setItem('chat-sound',on?'on':'off');} catch {}
  if (on) unlock();
};
window.addEventListener('storage',e=>{
  if (e.key==='chat-sound') setSound(e.newValue!=='off');
});
function chime() {
  if (!soundOn() || document.hidden) return;
  if (!audio) unlock();
  if (audio?.state!=='running') return;
  const t=audio.currentTime;
  const note=audio.createOscillator(), gain=audio.createGain();
  note.frequency.value=880;
  gain.gain.setValueAtTime(0,t);
  gain.gain.linearRampToValueAtTime(0.055,t+0.009);
  gain.gain.exponentialRampToValueAtTime(0.0001,t+0.26);
  note.connect(gain).connect(audio.destination);
  note.start(t);
  note.stop(t+0.27);
}

function child(parent, tag, cls) {
  const el = document.createElement(tag);
  if (cls) el.className = cls;
  parent.append(el);
  return el;
}
const edge = child(log,'div','edge');
// Keep the boundary in memory. Put it inside a line so history ordering,
// keyboard completion and downloads still see only real rows.
const divider=document.createElement('div');
divider.className='edge new-messages';
divider.textContent=/*t:chat_new*/'New messages';
let awaySince='', historyHead='0-0';
function markAway() {
  // Imported messages can predate the first event in the live stream.
  awaySince ||= cursor==='0-0' ? historyHead : cursor;
}
function clearDivider() {divider.remove();awaySince='';}
function markNewMessages() {
  let first;
  for (let el=log.lastElementChild;el!==edge;el=el.previousElementSibling) {
    const row=rows.get(el.dataset.key);
    if (row.news) continue;
    if (!earlier(awaySince,row.id)) break;
    if (!el.hidden && !row.removed && row.name!==me) first=el;
  }
  if (!first) divider.remove();
  else if (divider.parentElement!==first) first.prepend(divider);
}
// Match the site's clock even for readers in a different time zone.
const {timezone,zoneOffset} = document.body.dataset;
let chatClock;
try {
  chatClock=new Intl.DateTimeFormat('en-GB',{timeZone:timezone,hourCycle:'h23',hour:'2-digit',minute:'2-digit',second:'2-digit'});
} catch {} // Older devices may not know a recently added zone.
function timeStr(t) {
  return chatClock ? chatClock.format(t) : new Date(Number(t)+Number(zoneOffset)*1000).toISOString().slice(11,19);
}
function atEnd() { return log.scrollHeight-log.scrollTop-log.clientHeight<24; }
function follow() { log.scrollTop=log.scrollHeight; $('bottom').hidden=true; }

// iOS can pan to the focused input independently of resizing the viewport.
const viewport = window.visualViewport;
function placeRoom() {
  const style = document.body.style;
  // Safari reports the page scroll before updating offsetTop.
  style.top = Math.max(window.scrollY,viewport.offsetTop)+'px';
  style.left = viewport.offsetLeft+'px';
}
function fitRoom() {
  if (!viewport?.height || !viewport.width) return;
  const style = document.body.style;
  document.body.classList.toggle('short-room',viewport.height<220);
  style.setProperty('--room-height',viewport.height+'px');
  style.maxWidth = viewport.width+'px';
  placeRoom();
  if (!selected && $('bottom').hidden) follow();
}
if (viewport) {
  viewport.addEventListener('resize',fitRoom);
  viewport.addEventListener('scroll',placeRoom);
  window.addEventListener('scroll',placeRoom);
}
window.addEventListener('pageshow',fitRoom);
fitRoom();

function keep(fn) {
  // Hold the chosen message still while the picker is open, including
  // when new lines arrive or messages above it change height.
  const end = !selected && atEnd(), top = log.getBoundingClientRect().top;
  let anchor=selected?.row.el;
  if (!end && !anchor) {
    for (const el of log.children) {
      if (el!==edge && !el.hidden && el.getBoundingClientRect().bottom>=top) {anchor=el;break;}
    }
  }
  const y = anchor?.getBoundingClientRect().top;
  fn();
  if (end) follow();
  else if (anchor?.isConnected && !anchor.hidden) log.scrollTop+=anchor.getBoundingClientRect().top-y;
  if (selected) selected.scrollTop=log.scrollTop;
  $('bottom').hidden=atEnd();
}
function error(text) {
  $('chat-error').textContent=text;
  $('chat-error').hidden=!text;
}

const mutePanel=$('mute-panel');
const profile=$('chat-profile');
$('profile-close').onclick=()=>profile.close();
async function openProfile(row) {
  closePicker();
  profile.dataset.id=row.id;
  $('profile-name').textContent='@'+row.name;
  $('profile-avatar').replaceChildren(row.el.querySelector('.avatar').cloneNode(true));
  $('profile-link').href='/u/'+encodeURIComponent(row.name);
  const bio=$('profile-bio'), since=$('profile-since');
  bio.hidden=true;
  since.textContent=/*t:chat_loading*/'Loading profile…';
  profile.showModal();
  try {
    const data=await request({op:'profile',target:row.name});
    if (!profile.open || profile.dataset.id!==row.id) return;
    since.textContent=/*t:chat_joined*/'Joined '+data.Joined;
    bio.textContent=data.Bio;
    bio.hidden=!data.Bio;
  } catch {
    if (profile.dataset.id===row.id) since.textContent=/*t:chat_missing*/'Profile unavailable';
  }
}
$('muted').onclick=()=>{
  closePicker();
  mutePanel.showModal();
};
$('mute-close').onclick=()=>mutePanel.close();
function updateMutes(names,avatars) {
  if (names.length===muted.size && names.every(name=>muted.has(name))) return;
  muted.clear();
  const list=$('mute-list');
  const focused=Array.from(list.children).indexOf(document.activeElement.parentElement);
  list.replaceChildren();
  for (const name of names.sort()) {
    muted.add(name);
    const li=child(list,'li');
    li.innerHTML=avatars[name];
    child(li,'b').textContent='@'+name;
    const b=child(li,'button','secondary');
    b.value=name;
    b.textContent=/*t:chat_unmute*/'Unsilence';
    b.setAttribute('aria-label',/*t:chat_unmute_user*/'Unsilence @'+name);
    b.onclick=()=>enqueue({op:'unmute',target:name});
  }
  $('mute-empty').hidden=muted.size!==0;
  $('mute-info').hidden=muted.size===0;
  $('mute-total').textContent=$('mute-count').textContent=muted.size || '';
  if (focused>=0) {
    const next=list.children[focused] || list.lastElementChild;
    (next?.querySelector('button') || $('mute-close')).focus();
  }
  if (selected && muted.has(selected.row.name)) closePicker();
  if (profile.open && muted.has(rows.get(profile.dataset.id)?.name)) profile.close();
  if (muted.has(rows.get(images.viewer.dataset.id)?.name)) images.viewer.close();
  for (const row of rows.values()) if (row.name) row.el.hidden=muted.has(row.name);
  replies.mutesChanged();
}

// Reading never buys or renews a pass. Update existing lines only when
// access changes, so normal polls leave selection and scroll state alone.
function permissions(row) {
  const nick=row.el.querySelector('.handle');
  nick.disabled=!participating;
  if (participating) nick.dataset.hint=/*t:chat_reply_line*/'Reply to this line';
  else delete nick.dataset.hint;
  for (const b of row.el.querySelectorAll('.counts button')) b.disabled=!participating;
}
function access(until) {
  passUntil=until;
  const left=until-Date.now()-offset;
  if (left>0) {
    const min=Math.ceil(left/60000), label=(min>=60?Math.floor(min/60)+'h ':'')+(min%60?min%60+'m ':'')+/*t:chat_remaining*/'left';
    const clock=$('pass-time');
    if (clock.textContent!==label) {
      clock.textContent=label;
      clock.dateTime=new Date(until).toISOString();
      clock.dataset.hint=/*t:chat_expires*/'Chat pass ends at '+timeStr(until);
    }
  }
  if (participating===(left>0)) return;
  participating=left>0;
  closePicker();
  $('join-confirm').close();
  $('chat-access').hidden=participating;
  // Leave the unsent text selectable even if the user cannot renew yet.
  draft.readOnly=!participating;
  draft.disabled=false;
  $('composer').hidden=!participating && !draft.value && !images.file;
  $('attach').hidden=$('send').hidden=!participating;
  if (participating) {
    resize();
  } else {
    draft.blur();
    $('ban-confirm').close();
    $('ballot-support').hidden=true;
    $('price-confirm').close();
    $('format').setAttribute('aria-expanded','false');
    $('help').hidden=true;
    $('pass-note').textContent=(draft.value || images.file)?/*t:chat_expired*/'Pass expired. Your draft is still here.':passInfo;
  }
  for (const row of rows.values()) if (row.name) permissions(row);
}
$('join').onclick=()=>$('join-confirm').showModal();
$('join-cancel').onclick=()=>$('join-confirm').close();
$('join-yes').onclick=()=>{
  $('join-confirm').close();
  $('join').disabled=enqueue({op:'join',cost:$('join-yes').value});
};

function icon(btn,kind) {
  btn.innerHTML='<svg aria-hidden="true"><use href="/static/reactions.svg#'+kind+'"/></svg>';
}
function counts(row,line) {
  const group=row.el.querySelector('.counts');
  group.replaceChildren();
  row.mine=line.Mine;
  line.Counts.forEach((n,i)=>{
    if (!n) return;
    const kind=reactions[i], btn=child(group,'button');
    icon(btn,kind);
    btn.append(String(n));
    btn.setAttribute('aria-pressed',line.Mine===kind);
    btn.setAttribute('aria-label',picker.dataset[kind]+' '+n);
    btn.dataset.hint=picker.dataset[kind];
    btn.disabled=!participating;
    btn.onclick=()=>react(row,kind);
  });
}
function react(row,kind) {
  if (!participating) return;
  closePicker(true);
  enqueue({op:'react',id:row.id,kind:row.mine===kind?'':kind});
}
function closePicker(resume=false) {
  if (!selected) return;
  hideHint();
  const {row,following}=selected;
  row.el.querySelector('.add').setAttribute('aria-expanded','false');
  selected=null;
  picker.hidden=true;
  if (resume && following) follow();
}
const removeDialog=$('remove-confirm');
$('remove-cancel').onclick=()=>removeDialog.close();
$('remove-yes').onclick=()=>{
  const id=removeDialog.dataset.id;
  removeDialog.close();
  if (rows.has(id) && !rows.get(id).removed) enqueue({op:'remove',id});
};
removeDialog.onclose=()=>{
  delete removeDialog.dataset.id;
  $('remove-preview').textContent='';
};
function pickerAction(cls,symbol,label) {
  const b=child(picker,'button','action '+cls);
  b.innerHTML='<svg aria-hidden="true"><use href="#'+symbol+'"/></svg>';
  b.append(label);
  return b;
}
function choose(row,btn) {
  if (selected?.row===row) {closePicker(true);return;}
  closePicker();
  selected={row,following:atEnd(),scrollTop:log.scrollTop};
  btn.setAttribute('aria-expanded','true');
  picker.replaceChildren();
  for (const kind of participating?reactions:[]) {
    const b=child(picker,'button');
    icon(b,kind);
    b.dataset.hint=picker.dataset[kind]+/*t:chat_free*/' · Free';
    b.setAttribute('aria-label',picker.dataset[kind]);
    b.onclick=()=>react(row,kind);
  }
  if (participating) {
    pickerAction('reply-action','reply-line',/*t:chat_reply*/'Reply').onclick=()=>{
      closePicker(true);
      replies.reply(row);
    };
  }
  pickerAction('copy-action','copy-message',/*t:chat_copy*/'Copy message').onclick=async()=>{
    closePicker(true);
    btn.focus({preventScroll:true});
    try {
      await navigator.clipboard.writeText(row.text);
      toast(/*t:chat_copied*/'Message copied');
    } catch {
      toast(/*t:chat_copy_failed*/'Couldn’t copy. Select the message and copy it manually.');
    }
  };
  if (row.name!==me) {
    const b=pickerAction('mute-action','silenced-person',/*t:chat_mute*/'Silence for yourself');
    b.dataset.hint=/*t:chat_hide*/'Hide messages and mention alerts from @'+row.name;
    b.onclick=()=>{
      closePicker(true);
      enqueue({op:'mute',target:row.name});
    };
  }
  if (moderator) {
    const b=pickerAction('remove','trash',/*t:chat_remove*/'Remove message');
    b.setAttribute('aria-haspopup','dialog');
    b.onclick=()=>{
      closePicker();
      btn.focus({preventScroll:true});
      removeDialog.dataset.id=row.id;
      $('remove-preview').textContent='@'+row.name+' · '+row.text;
      removeDialog.showModal();
    };
  }
  if (participating) ballot.addAction(pickerAction,row);
  const rect=btn.getBoundingClientRect();
  picker.hidden=false;
  picker.style.left=Math.max(4,Math.min(innerWidth-4,rect.right)-picker.offsetWidth)+'px';
  const above=rect.top-picker.offsetHeight-3;
  picker.style.top=Math.max(4,above>=4?above:Math.min(rect.bottom+3,innerHeight-picker.offsetHeight-4))+'px';
  picker.firstElementChild.focus({preventScroll:true});
}

// Measure rendered lines, including soft wraps. Only long messages get a
// separate tools row. Leave the IRC line and its reactions inline otherwise.
const folds=new ResizeObserver(entries=>{
  const changes=[];
  for (const {target:word,contentRect} of entries) {
    if (!word.isConnected) continue;
    if (contentRect.height<=120 && !word.classList.contains('foldable')) continue;
    const passage=word.firstElementChild, toggle=word.querySelector('.fold-toggle');
    const height=toggle ? passage.scrollHeight : passage.getBoundingClientRect().height;
    if ((height>120)!==!!toggle) changes.push({word,passage,toggle});
  }
  if (!changes.length) return;
  keep(()=>{
    for (const {word,passage,toggle} of changes) {
      if (toggle) {
        word.classList.remove('foldable','expanded');
        passage.onfocusin=null;
        toggle.remove();
        continue;
      }
      word.classList.add('foldable');
      const b=document.createElement('button');
      b.className='fold-toggle';
      b.setAttribute('aria-controls',passage.id);
      function show(open) {
        word.classList.toggle('expanded',open);
        b.setAttribute('aria-expanded',open);
        b.textContent=open?/*t:chat_less*/'− Show less':/*t:chat_more*/'+ Show more';
      }
      show(false);
      b.onclick=()=>{
        const top=word.getBoundingClientRect().top;
        show(!word.classList.contains('expanded'));
        log.scrollTop+=word.getBoundingClientRect().top-top;
        if (b.getBoundingClientRect().top<log.getBoundingClientRect().top) b.scrollIntoView({block:'nearest'});
      };
      // Tabbing to a link below the preview must reveal it.
      passage.onfocusin=e=>{
        if (e.target.getBoundingClientRect().bottom>passage.getBoundingClientRect().bottom) show(true);
      };
      passage.after(b);
    }
  });
});
function remove(row) {
  folds.unobserve(row.el.querySelector('.wording'));
  if (selected?.row===row) closePicker();
  if (removeDialog.dataset.id===row.id) removeDialog.close();
  if (profile.dataset.id===row.id) profile.close();
  if (images.viewer.dataset.id===row.id) images.viewer.close();
  replies.forget(row.id);
  rows.delete(row.id);
  row.el.remove();
}
function timestamp(word,ts) {
  const time=child(word,'time');
  time.dataset.hint=timeStr(ts);
  time.textContent=time.dataset.hint.slice(0,5);
}
function insert(id,ts,details) {
  const el=document.createElement('div');
  el.className='line';
  const word=child(el,'div','wording');
  const row={el,id,ts,...details};
  rows.set(id,row);
  // Most traffic is appended. Backfill and news can arrive out of order.
  const seq=row.news ? 0 : Number(id.split('-')[1]);
  let prev=log.lastElementChild;
  const first=edge.nextElementSibling;
  if (first && (first.ts>ts || first.ts===ts && first.seq>seq)) prev=edge;
  while (prev!==edge && (prev.ts>ts || prev.ts===ts && prev.seq>seq)) prev=prev.previousElementSibling;
  el.dataset.key=id; el.ts=ts; el.seq=seq; prev.after(el);
  return {row,word};
}
function message(line,avatars) {
  const id=line.ID, known=rows.get(id), ts=Number(id.split('-')[0]);
  if (line.Removed) {
    if (known?.removed) return;
    if (known) remove(known);
    else replies.forget(id);
    if (!known && line.Change) return; // Wait for this page of history.
    const {row,word}=insert(id,ts,{removed:true});
    row.el.classList.add('removed-line');
    child(word,'span','message').textContent=/*t:chat_removed*/'Message removed';
    timestamp(word,ts);
    return;
  }
  if (!line.Name) {if (known) remove(known);return;}
  if (known) {counts(known,line);return;}
  if (line.Change) return; // A reaction to history we haven't loaded yet.
  const {row,word}=insert(id,ts,{name:line.Name,text:transcript(line)});
  row.el.hidden=muted.has(row.name);
  // Only the site's avatar and Markdown renderers supply markup.
  const passage=child(word,'span','passage');
  passage.id='message-'+id;
  const nick=child(passage,'span','nick');
  const avatar=child(nick,'button','profile-button');
  avatar.innerHTML=avatars[row.name];
  avatar.setAttribute('aria-label',/*t:chat_view_user*/'View profile of @'+row.name);
  avatar.setAttribute('aria-haspopup','dialog');
  avatar.dataset.hint=/*t:chat_profile*/'View profile';
  avatar.onclick=()=>openProfile(row);
  const handle=child(nick,'button','handle');
  handle.textContent=row.name;
  handle.onclick=()=>replies.reply(row);
  const msg=child(passage,'span','message');
  msg.innerHTML=line.HTML || '';
  if (line.Width) images.show(row,line);
  replies.decorate(row,msg,line.Refs);
  for (const link of msg.querySelectorAll('a')) {
    link.target='_blank';
    link.rel='noopener noreferrer';
  }
  child(word,'span','counts');
  counts(row,line);
  timestamp(word,row.el.ts);
  const btn=child(child(word,'span','react-anchor'),'button','add');
  btn.dataset.hint=/*t:chat_actions*/'Message actions';
  btn.setAttribute('aria-label',/*t:chat_user_actions*/'Message actions for @'+row.name);
  btn.setAttribute('aria-controls','picker');
  btn.setAttribute('aria-expanded','false');
  btn.innerHTML='<svg aria-hidden="true"><use href="#message-actions"/></svg>';
  btn.onclick=()=>choose(row,btn);
  permissions(row);
  folds.observe(word);
  return !row.el.hidden && row.el.classList.contains('addressed');
}
function announcements(stories) {
  const present=new Set();
  for (const s of stories) {
    const id=s.URL;
    present.add(id);
    const existing=rows.get(id);
    if (existing?.text===s.Title) continue;
    if (existing) remove(existing);
    const {row,word}=insert(id,s.Time,{news:true,text:s.Title});
    row.el.classList.add('notice-line');
    const nick=child(word,'span','nick');
    nick.innerHTML='<svg width="16" height="16" aria-hidden="true"><use href="#news"/></svg>';
    nick.append(/*t:chat_source*/'From Home');
    const link=child(word,'a');
    link.textContent=s.Title;
    link.href=s.URL;
    link.target='_blank';
    link.rel='noopener noreferrer';
    link.dataset.hint=/*t:chat_open*/'Open discussion in a new tab';
    child(link,'span','external').textContent='↗';
    timestamp(word,s.Time);
  }
  for (const row of rows.values()) {
    if (row.news && !present.has(row.id)) remove(row);
  }
}
// Stream IDs can share a millisecond. Compare the sequence as a number too.
function earlier(id,bound) {
  const [time,seq]=id.split('-'), [start,index]=bound.split('-');
  return +time<+start || (+time===+start && +seq<+index);
}
let oldest='';
function trimHistory(bound) {
  if (oldest===bound) return;
  oldest=bound;
  if (older && (!bound || !earlier(bound,older))) older='';
  for (let el=edge.nextElementSibling; el;) {
    const row=rows.get(el.dataset.key);
    el=el.nextElementSibling;
    if (row.news) continue;
    if (bound && !earlier(row.id,bound)) break;
    remove(row);
  }
  replies.trim(bound);
  updateLabels();
}
function updateLabels() {
  const floor=Number((older||oldest).split('-')[0]);
  for (const row of rows.values()) if (row.news) row.el.hidden=!news || row.ts<floor;
  edge.textContent=older ? /*t:chat_older*/'Scroll up for earlier messages' :
    edge.nextElementSibling ? /*t:chat_start*/'Start of chat history' : /*t:chat_empty*/'No messages yet';
}
function apply(page,op) {
  offset=page.Now-Date.now();
  access(page.PassUntil||0);
  $('active').textContent=page.Active+/*t:chat_present*/' active';
  if (page.Reset) {
    for (const row of rows.values()) if (!row.news) remove(row);
    cursor=older=awaySince='';
    live=false;
  }
  const initial=!cursor;
  if (!initial && (!atEnd() || !document.hasFocus() || document.hidden)) markAway();
  if (op==='older') older=page.More?page.Cursor:'';
  else if (!cursor) {
    cursor=page.First;
    historyHead=page.Lines?.[0]?.ID || '0-0';
    older=page.More?page.Cursor:'';
  } else cursor=page.Cursor;
  revision=page.Revision;
  if (page.Muted) updateMutes(page.Muted,page.Avatars);
  if (page.News) announcements(page.News);
  // One chime per live batch. History, reactions and reconnects are silent.
  let mentioned=false;
  for (const line of page.Lines||[]) {
    if (message(line,page.Avatars) && rows.get(line.ID).ts>page.Now-6000) mentioned=true;
  }
  if (op!=='older') {
    if (live && mentioned) chime();
    live=!document.hidden && (initial || !page.More);
  }
  trimHistory(page.Oldest);
  if (op==='send') clearDivider();
  else if (awaySince && (page.Lines || page.Muted)) markNewMessages();
  ballot.update(page,older,participating);
  if (page.News || page.Lines || op==='older') updateLabels();
}

async function request(fields) {
  const body=fields.image ? new FormData() : new URLSearchParams();
  for (const [key,val] of Object.entries({csrf:room.dataset.csrf,revision,...fields})) body.append(key,val);
  const res=await fetch('/chat/sync',{
    method:'POST',body,
    signal:AbortSignal.timeout(10000)
  });
  if (!res.ok) {
    if (res.status===402) {
      keep(()=>access(0));
      throw new Error(/*t:chat_renew*/'Your chat pass expired. Join again to participate.');
    }
    if (res.status===401 || res.status===403) {
      stopped=true;
      participating=undefined;
      passUntil=0;
      $('composer').hidden=$('chat-access').hidden=true;
      $('join-confirm').close();
      removeDialog.close();
      profile.close();
      images.viewer.close();
      $('toast').hidden=true;
      clearDivider();
      closePicker();
      ballot.reset();
      folds.disconnect();
      $('price-confirm').close();
      receipt=null;
      actions.length=0;
      replies.reset();
      for (const id of rows.keys()) replies.forget(id);
      rows.clear();
      log.replaceChildren(edge);
      $('active').textContent=/*t:chat_offline*/'Disconnected';
      $('send').disabled=$('save').disabled=draft.disabled=true;
      const wait=Number(res.headers.get('Retry-After'));
      if (res.status===403 && wait>0 && wait<=3600) {
        setTimeout(()=>{
          cursor=older=revision='';
          live=stopped=false;
          $('attach').disabled=$('detach').disabled=$('send').disabled=false;
          error('');
          schedule(0);
        },wait*1000);
      }
    }
    const message=await res.text();
    throw new Error(message.length<240 ? message.trim() : /*t:chat_reload*/'Chat unavailable. Reload to reconnect.');
  }
  window.showBalance?.(res);
  if (fields.op==='read' && !saving && !actions.length && !selected && !draft.value && !images.preparing && !images.file && !images.viewer.open && atEnd()) {
    window.refreshIfChanged?.(res);
  }
  return res.json();
}
const actions=[];
function enqueue(action) {
  if (stopped || actions.length>=8) return false;
  actions.push(action);
  sync();
  return true;
}
function schedule(delay=2000) {
  clearTimeout(timer);
  if (!stopped && !document.hidden) timer=setTimeout(sync,delay);
}
async function sync() {
  if (busy || stopped || (document.hidden&&!actions.length)) return;
  busy=true;
  const action=actions.shift();
  const back=!action && older && (log.scrollTop<80 || replies.needHistory(older));
  const data=action||{op:back?'older':'read'};
  let delay=2000;
  try {
    const catchingUp=!!cursor && !back;
    const page=await request({...data,cursor:back?older:cursor});
    const following=!selected && atEnd();
    const reloaded=!cursor && performance.getEntriesByType('navigation')[0]?.type==='reload';
    const previousMark=divider.parentElement;
    keep(()=>apply(page,data.op));
    if (awaySince && !back) {
      // Stop at the first missed line on return, but never pull a reader
      // back to a marker they've already scrolled past.
      if (following && divider.isConnected && divider.parentElement!==previousMark &&
          divider.getBoundingClientRect().top<log.getBoundingClientRect().top) {
        divider.scrollIntoView({block:'start'});
      }
      if (!page.More && document.hasFocus() && !document.hidden && atEnd()) awaySince='';
    }
    replies.refresh(older,back);
    if (action || $('chat-error').dataset.offline) error('');
    delete $('chat-error').dataset.offline;
    // A reader may already have focused a control while the first sync ran.
    if (participating && (data.op==='join' || (reloaded && document.activeElement===document.body))) {
      draft.focus({preventScroll:true});
    }
    if (data.op==='mute' && muted.has(data.target)) {
      const undo=$('mute-list').querySelector('button[value="'+CSS.escape(data.target)+'"]');
      toast('@'+data.target+/*t:chat_muted*/' silenced',undo);
    }
    if (data.op==='unmute') $('toast').hidden=true;
    if (data.op==='send') {
      receipt=null;
      if (data.image===images.file) images.clear();
      if (draft.value===data.text) {
        draft.value='';
        replies.reset();
        resize();
        if (!participating) {
          $('composer').hidden=true;
          $('pass-note').textContent=passInfo;
        }
      }
      follow();
    }
    if (replies.needHistory(older) || catchingUp && page.More || older && log.scrollHeight<=log.clientHeight+30) delay=80;
    if (!saving && !stopped) $('save').disabled=false;
  } catch (e) {
    if (data.op==='unmute') mutePanel.close();
    const lost=(data.cost || data.image) && (e instanceof TypeError || e.name==='TimeoutError' || e.name==='SyntaxError');
    if (!action || lost && data.op==='join') {live=false;$('chat-error').dataset.offline='1';}
    if (!lost) error(e.message);
    else if (data.op==='join') error(/*t:chat_check*/'No confirmation received. Checking your chat pass…');
    else if (!data.cost) error(/*t:chat_image_retry*/'No confirmation received. Retry this same image here to avoid sending it twice.');
    else error(/*t:chat_retry*/'No confirmation received. Retry this unchanged draft here within an hour to avoid a second charge.');
    delay=5000;
  } finally {
    if (data.op==='join') $('join').disabled=false;
    if (data.op==='send') $('attach').disabled=$('detach').disabled=$('send').disabled=stopped;
    if (data.op==='support-ban' || data.op==='request-ban') ballot.done();
    busy=false;
    if (actions.length && !stopped) sync();
    else schedule(delay);
  }
}
// Use source characters and nonempty lines so the price is the same on
// every screen. The server independently normalizes and checks the price.
function longMessage(text) {
  if (text.length<=includedChars && !/[\n\u2028\u2029]/.test(text)) return false;
  const lines=text.replace(/^\p{White_Space}+|\p{White_Space}+$/gu,'').split(/[\n\u2028\u2029]/u);
  const parts=[];
  let blank=false, visible=0;
  for (const line of lines) {
    if (!/[^\p{White_Space}\p{Cf}\u2800\u3164]/u.test(line)) {blank=parts.length>0;continue;}
    if (++visible>3) return true;
    if (blank) parts.push('');
    parts.push(line);
    blank=false;
  }
  return [...parts.join('\n')].length>includedChars;
}
function resize() {
  const paid=longMessage(draft.value);
  if ($('send-cost').hidden===paid) {
    $('send-cost').hidden=!paid;
    $('price-hint').hidden=!paid;
    $('send').setAttribute('aria-label',paid?/*t:chat_price*/'Send for 3 streetcred':/*t:chat_send*/'Send');
  }
  draft.style.height='auto';
  draft.style.height=Math.min(132,draft.scrollHeight)+'px';
}
let receipt;
const price=$('price-confirm');
$('price-cancel').onclick=()=>price.close();
$('price-yes').onclick=()=>{price.close();submit(true);};
function submit(confirmed=false) {
  const text=draft.value;
  if (!participating || $('send').disabled || images.preparing || (!text.trim() && !images.file) || actions.length>=8) return;
  const action={op:'send',text,refs:replies.refs()};
  if (longMessage(text)) {
    if (!confirmed) {price.showModal();return;}
    action.cost=3;
  }
  if (images.file) action.image=images.file;
  if (action.image || action.cost) {
    if (receipt?.text!==text || receipt.image!==action.image) {
      receipt={text,image:action.image,nonce:crypto.randomUUID().replaceAll('-','')};
    }
    action.nonce=receipt.nonce;
  }
  $('attach').disabled=$('detach').disabled=$('send').disabled=true;
  enqueue(action);
  draft.focus({preventScroll:true});
}

// Get a fresh snapshot so Save also covers the part not scrolled into view.
// Never trust the local clock or export messages the server has removed.
let saving=false;
async function save() {
  const button=$('save'), includeNews=news;
  saving=button.disabled=true;
  const lines=[];
  try {
    let page=await request({op:'read',revision:''});
    const excluded=new Set(page.Muted||muted);
    if (includeNews) for (const story of page.News||[]) {
      lines.push({ts:story.Time,prefix:'*** Home: ',text:story.Title+' · '+location.origin+story.URL});
    }
    for (;;) {
      for (const l of page.Lines||[]) {
        if (l.Name && !excluded.has(l.Name)) lines.push({id:l.ID,ts:Number(l.ID.split('-')[0]),prefix:'<'+l.Name+'> ',text:transcript(l)});
      }
      if (!page.More) break;
      page=await request({op:'older',cursor:page.Cursor,revision:page.Revision});
    }
    if (stopped) return;
    const out=[];
    for (const l of lines.reverse().sort((a,b)=>a.ts-b.ts)) {
      if (l.id ? !page.Oldest || earlier(l.id,page.Oldest) : l.ts<Number(page.Oldest.split('-')[0])) continue;
      for (const line of l.text.replace(/[\u0000-\u0009\u000b-\u001f\u007f\u0085\u2028\u2029]/g,' ').split('\n')) {
        out.push('['+timeStr(l.ts)+'] '+l.prefix+line);
      }
    }
    const a=child(document.body,'a');
    a.href=URL.createObjectURL(new Blob([out.join('\n')+'\n'],{type:'text/plain;charset=utf-8'}));
    a.download='macchinazero-home-'+new Date().toISOString().slice(0,16).replace(/:/g,'')+'.txt';
    a.click();a.remove();setTimeout(()=>URL.revokeObjectURL(a.href),3000);
  } catch (e) {error(e.message);}
  finally {saving=false;button.disabled=stopped;}
}
$('bottom').onclick=()=>{replies.resetJump();clearDivider();follow();};
$('ann').onclick=()=>keep(()=>{
  setNews(!news);
  try {localStorage.setItem('chat-news',news?'on':'off');} catch {}
  updateLabels();
});
$('format').onclick=()=>{
  $('help').hidden=!$('help').hidden;
  $('format').setAttribute('aria-expanded',!$('help').hidden);
};
$('send').onclick=()=>submit();
$('save').onclick=save;
draft.onkeydown=e=>{
  if (!participating || e.isComposing) return;
  if (replies.key(e)) {e.preventDefault();e.stopPropagation();return;}
  if (e.key==='Enter'&&!e.shiftKey) {e.preventDefault();submit();}
};
draft.oninput=()=>keep(resize);
document.addEventListener('keydown',e=>{
  if (e.key==='Escape' && !document.querySelector('dialog[open]')) {
    closePicker(true);
    draft.focus({preventScroll:true});
    $('help').hidden=true;
    $('format').setAttribute('aria-expanded','false');
  }
});
document.addEventListener('pointerdown',e=>{if (!e.target.closest('#picker,.add')) closePicker();});
function clearTap() {log.querySelector('.tapped')?.classList.remove('tapped');}
document.addEventListener('click',e=>{
  const line=e.target.closest('#log .line:not(.notice-line,.removed-line)');
  const reveal=line && !line.classList.contains('tapped') && !e.target.closest('button,a,.nick') &&
    (e.pointerType==='touch' || matchMedia('(hover:none)').matches) && getSelection().isCollapsed;
  clearTap();
  if (reveal) line.classList.add('tapped');
});
log.addEventListener('scroll',()=>{
  $('bottom').hidden=atEnd();
  if (selected && log.scrollTop!==selected.scrollTop) closePicker();
  clearTap();
  if (older && log.scrollTop<80) schedule(30);
},{passive:true});
window.addEventListener('blur',markAway);
window.addEventListener('focus',()=>schedule(0));
document.addEventListener('visibilitychange',()=>{
  if (document.hidden) markAway();
  live=false;replies.expire();schedule(0);
});
window.addEventListener('offline',()=>{live=false;});
window.addEventListener('pageshow',e=>{if(e.persisted) {replies.expire();schedule(0);}});
window.addEventListener('online',()=>schedule(0));
setInterval(()=>{
  replies.expire();
  ballot.tick();
  if (participating) {
    if (passUntil<=Date.now()+offset) keep(()=>access(0));
    else access(passUntil);
  }
},1000);
sync();
