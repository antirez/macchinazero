// Nicknames, excerpts and avatars all come from the room. No member search,
// keystrokes or drafts go to the server.
const $=id=>document.getElementById(id);
const log=$('log'), draft=$('draft'), list=$('speakers'), preview=$('source-preview');
const back=$('return-line'), me=$('self').querySelector('span').textContent;
const arrow='<svg aria-hidden="true"><use href="#reply-line"/></svg>';
const recent=10*60*1000;
const token=/@([a-z0-9][a-z0-9_]{2,15})(?![\p{L}\p{N}_])/giu;
function color(name) {
  let hash=0;
  for (const ch of name) hash=(hash*31+ch.charCodeAt(0))>>>0;
  return 'var(--c'+(hash%9)+')';
}
function excerpt(el,row) {
  el.style.setProperty('--nick',color(row.name));
  const name=document.createElement('b'), text=document.createElement('span');
  name.textContent='@'+row.name;
  text.textContent=row.el.querySelector('.message').textContent.replace(/\s+/g,' ').trim().slice(0,160);
  el.append(row.el.querySelector('.avatar').cloneNode(true),name,text,row.el.querySelector('time').cloneNode(true));
}

export function mentions({rows,earlier,muted,clock,resize,load}) {
  $('chat').style.setProperty('--me',color(me));
  let searching=false, choices=[], index=0, start=0, previous='', bindings=[];
  let pending, origin, lit, trigger, glow;
  const links=new Map();
  const bracket=document.createElement('span');
  bracket.id='line-join';
  bracket.hidden=true;
  $('chat').querySelector('.viewport').append(bracket);

  function speakers(prefix) {
    const matches=[], names=new Set([me]);
    const cutoff=clock()-recent;
    for (let el=log.lastElementChild;el && el.ts>cutoff;el=el.previousElementSibling) {
      const row=rows.get(el.dataset.key);
      if (!row?.name || el.hidden || names.has(row.name) || !row.name.startsWith(prefix)) continue;
      names.add(row.name);
      matches.push(row);
      if (matches.length===5) break;
    }
    return matches;
  }
  function close() {
    searching=false;
    choices=[];
    list.hidden=true;
    list.replaceChildren();
    draft.removeAttribute('aria-activedescendant');
  }
  function select(i) {
    index=(i+choices.length)%choices.length;
    const option=list.children[index];
    for (const el of list.children) el.setAttribute('aria-selected',el===option);
    draft.setAttribute('aria-activedescendant',option.id);
    option.scrollIntoView({block:'nearest'});
  }
  function suggest() {
    const at=draft.selectionStart, before=draft.value.slice(0,at);
    const match=before.match(/(?:^|[\s([{,;:!?])(@[a-z0-9_]{0,16})$/i);
    if (draft.readOnly || !match || at!==draft.selectionEnd || document.activeElement!==draft ||
        /[a-z0-9_]/i.test(draft.value[at]||'') || before.split('`').length%2===0 ||
        /(?:^|\s)https?:\/\/\S*$/i.test(before)) {close();return;}
    start=at-match[1].length;
    const next=speakers(match[1].slice(1).toLowerCase());
    if (!next.length) {close();searching=true;return;}
    if (choices.length===next.length && choices.every((r,i)=>r===next[i])) return;
    close();
    searching=true;
    $('help').hidden=true;
    $('format').setAttribute('aria-expanded','false');
    choices=next;
    for (const [i,row] of choices.entries()) {
      const option=document.createElement('div');
      option.id='speaker-'+i;
      option.setAttribute('role','option');
      excerpt(option,row);
      option.onpointerdown=e=>e.preventDefault();
      option.onclick=()=>complete(row,start);
      list.append(option);
    }
    list.hidden=false;
    select(0);
  }
  // Track only the selected tokens through edits. Changing or erasing one
  // detaches the pointer, even if the same name is typed again later.
  function changed() {
    const text=draft.value;
    if (bindings.length) {
      let left=0, right=previous.length;
      const delta=text.length-right;
      while (left<right && text[left]===previous[left]) left++;
      while (right>left && right+delta>left && text[right+delta-1]===previous[right-1]) right--;
      bindings=bindings.filter(b=>{
        if (b.at>=right) b.at+=delta;
        else if (b.at+b.name.length+1>left) return false;
        return text.slice(b.at,b.at+1+b.name.length)==='@'+b.name &&
          !/[\p{L}\p{N}_]/u.test(text[b.at+1+b.name.length]||'');
      });
    }
    previous=text;
  }
  function complete(row,from,to=draft.selectionEnd) {
    close();
    if (draft.readOnly || !rows.has(row.id)) return;
    const pad=from && !/[\s([{,;:!?]/.test(draft.value[from-1])?' ':'';
    const value=pad+'@'+row.name+(!/^[\s.,;:!?)]/.test(draft.value.slice(to))?' ':'');
    if (draft.value.length+value.length-(to-from)>draft.maxLength) return;
    draft.setRangeText(value,from,to,'end');
    changed();
    bindings=bindings.filter(b=>b.at!==from+pad.length);
    bindings.push({at:from+pad.length,name:row.name,id:row.id});
    draft.focus({preventScroll:true});
    resize();
    light(row);
    glow=setTimeout(clearLight,1600);
  }
  function key(e) {
    if (choices.length) {
      if (e.key==='ArrowDown' || e.key==='ArrowUp') {
        select(index+(e.key==='ArrowDown'?1:-1));
        return true;
      }
      if (!e.shiftKey && (e.key==='Enter'||e.key==='Tab')) {
        complete(choices[index],start);
        return true;
      }
      if (e.key==='Escape') {close();return true;}
    }
    if (e.key!=='Tab'||e.shiftKey||draft.selectionStart!==draft.selectionEnd) return false;
    const at=draft.selectionStart;
    const prefix=draft.value.slice(0,at).match(/(?:^|\s)([a-z0-9_]+)$/i)?.[1];
    if (!prefix) return false;
    const matches=speakers(prefix.toLowerCase());
    if (matches.length!==1) return false;
    const from=at-prefix.length;
    draft.setRangeText(matches[0].name+(from?' ':': '),from,at,'end');
    changed();resize();
    return true;
  }
  draft.addEventListener('input',e=>{
    changed();
    if (!e.isComposing) {suggest();if (searching) load();}
  });
  draft.addEventListener('compositionstart',close);
  draft.addEventListener('compositionend',suggest);
  draft.addEventListener('blur',close);
  draft.addEventListener('select',()=>{if (draft.selectionStart!==draft.selectionEnd) close();});
  draft.addEventListener('click',suggest);
  draft.addEventListener('keyup',e=>{
    if (['ArrowLeft','ArrowRight','End','Home'].includes(e.key)) suggest();
  });
  function refs() {
    const ordinals=new Map(), result=[];
    for (const match of draft.value.matchAll(token)) {
      const name=match[1].toLowerCase(), n=ordinals.get(name)||0;
      ordinals.set(name,n+1);
      const b=bindings.find(b=>b.at===match.index && b.name===name);
      if (b && rows.has(b.id)) result.push(name+'.'+n+'='+b.id);
    }
    return result.slice(0,8).join(',');
  }
  function clearLight() {
    clearTimeout(glow);
    lit?.el.classList.remove('source-line');
    lit=null;
    bracket.hidden=true;
    preview.hidden=true;
    preview.replaceChildren();
    trigger=null;
  }
  function light(row) {
    clearLight();
    lit=row;
    row.el.classList.add('source-line');
  }
  preview.onpointerdown=e=>e.preventDefault();
  preview.onpointerenter=()=>clearTimeout(glow);
  preview.onpointerleave=e=>{if (e.pointerType==='mouse') clearLight();};
  function show(button,touch=false) {
    const source=rows.get(button.dataset.source);
    const rect=button.getBoundingClientRect(), box=log.getBoundingClientRect();
    if (source) {
      light(source);
      const pos=source.el.getBoundingClientRect();
      if (pos.top>=box.top && pos.bottom<=box.bottom) {
        const avatar=source.el.querySelector('.avatar').getBoundingClientRect();
        const center=avatar.top+avatar.height/2;
        bracket.style.color=color(source.name);
        bracket.style.top=(center-box.top)+'px';
        bracket.style.height=Math.max(0,rect.top+rect.height/2-center)+'px';
        bracket.hidden=false;
        trigger=button;
        if (touch) glow=setTimeout(clearLight,3200);
        return;
      }
    } else clearLight();
    trigger=button;
    if (source) excerpt(preview,source);
    else preview.textContent='Earlier message by '+button.textContent;
    const go=document.createElement('button');
    go.textContent='Go to line ↑';
    go.onclick=()=>jump(button);
    preview.append(go);
    preview.hidden=false;
    preview.style.left=Math.max(6,Math.min(innerWidth-preview.offsetWidth-6,rect.left-8))+'px';
    preview.style.top=(rect.top>preview.offsetHeight+12 ? rect.top-preview.offsetHeight-6 : rect.bottom+6)+'px';
  }
  function jump(button) {
    clearLight();
    pending=button;
    resolve();
    if (pending) load();
  }
  function resolve() {
    if (!pending) return;
    const target=rows.get(pending.dataset.source);
    if (!target) return;
    if (target.el.hidden) {resetJump();return;}
    back.hidden=true;
    origin=pending;
    pending=null;
    const pos=target.el.getBoundingClientRect(), box=log.getBoundingClientRect();
    if (pos.top<box.top || pos.bottom>box.bottom) {
      target.el.scrollIntoView({block:'center'});
      back.hidden=!log.contains(origin);
    }
    light(target);
    glow=setTimeout(clearLight,3200);
  }
  function resetJump() {pending=origin=null; back.hidden=true;clearLight();}
  back.onclick=()=>{
    const reply=origin;
    resetJump();
    if (reply?.isConnected) {
      reply.scrollIntoView({block:'center'});
      reply.focus({preventScroll:true});
    }
  };
  log.addEventListener('scroll',()=>{if (trigger) clearLight();});
  document.addEventListener('pointerdown',e=>{
    if (!e.target.closest('#source-preview,.mention')) clearLight();
  });
  document.addEventListener('keydown',e=>{if (e.key==='Escape') resetJump();});

  // Walk the site's rendered Markdown. Neither code nor links are interactive
  // mentions. A typed, unselected handle has color but no inferred parent.
  function decorate(row,nick,msg,refs) {
    row.el.style.setProperty('--nick',color(row.name));
    nick.onclick=()=>complete(row,draft.selectionStart);
    nick.onkeydown=e=>{
      if (e.key==='Enter'||e.key===' ') {e.preventDefault();nick.click();}
    };
    // Bare Tab completion also uses the traditional IRC "nick: " prefix.
    if (row.name!==me && row.text.toLowerCase().startsWith(me+':')) row.el.classList.add('addressed');
    if (!row.text.includes('@')) return;
    const targets=new URLSearchParams((refs||'').replaceAll(',','&'));
    const walker=document.createTreeWalker(msg,NodeFilter.SHOW_TEXT), nodes=[];
    while (walker.nextNode()) nodes.push(walker.currentNode);
    const ordinals=new Map();
    for (const text of nodes) {
      const literal=text.parentElement.closest('a,code,pre');
      let last=0;
      const part=document.createDocumentFragment();
      for (const match of text.data.matchAll(token)) {
        const name=match[1].toLowerCase(), n=ordinals.get(name)||0;
        ordinals.set(name,n+1);
        if (literal || /[\p{L}\p{N}_@/\\]/u.test(text.data[match.index-1]||'')) continue;
        part.append(text.data.slice(last,match.index));
        const source=targets.get(name+'.'+n);
        const el=document.createElement(source?'button':'span');
        el.className='mention'+(name===me?' for-me':'');
        if (name===me && row.name!==me) row.el.classList.add('addressed');
        el.style.setProperty('--nick',color(name));
        if (source) {
          el.dataset.source=source;
          el.dataset.speaker=name;
          el.disabled=muted.has(name);
          el.setAttribute('aria-label','Go to the message by '+name);
          el.innerHTML=arrow;
          el.onpointerenter=e=>{if (!el.disabled && e.pointerType==='mouse') show(el);};
          el.onpointerleave=e=>{
            if (trigger!==el || e.pointerType!=='mouse') return;
            if (preview.hidden) clearLight();
            else glow=setTimeout(clearLight,160);
          };
          el.onfocus=()=>{if (el.matches(':focus-visible')) show(el);};
          el.onblur=e=>{if (trigger===el && !preview.contains(e.relatedTarget)) clearLight();};
          el.onclick=e=>{
            if (e.pointerType==='touch') show(el,true);
            else jump(el);
          };
          if (!links.has(source)) links.set(source,new Set());
          links.get(source).add(el);
        }
        el.append(match[0]);
        part.append(el);
        last=match.index+match[0].length;
      }
      if (last) {part.append(text.data.slice(last));text.replaceWith(part);}
    }
  }
  function mutesChanged() {
    resetJump();
    if (searching) suggest();
    for (const group of links.values()) {
      for (const link of group) link.disabled=muted.has(link.dataset.speaker);
    }
  }
  function forget(id) {
    for (const el of rows.get(id)?.el.querySelectorAll('[data-source]')||[]) {
      const group=links.get(el.dataset.source);
      if (group && group.delete(el) && !group.size) links.delete(el.dataset.source);
      if (trigger===el || pending===el || origin===el) resetJump();
    }
    bindings=bindings.filter(b=>b.id!==id);
    if (lit?.id===id || trigger?.dataset.source===id) clearLight();
    if (pending?.dataset.source===id || origin?.dataset.source===id) resetJump();
    if (choices.some(r=>r.id===id)) close();
    for (const el of links.get(id)||[]) {
      const name=document.createElement('span');
      name.className=el.className;
      name.style.setProperty('--nick',el.style.getPropertyValue('--nick'));
      name.textContent=el.textContent;
      el.replaceWith(name);
    }
    links.delete(id);
  }
  function refresh(older,backfill) {
    if (pending) {
      resolve();
      if (pending && (!older || Number(older.split('-')[0])<Number(pending.dataset.source.split('-')[0]))) forget(pending.dataset.source);
    }
    if (searching && backfill && choices.length<5) suggest();
  }
  function needHistory(older) {
    return !!older && (!!pending || searching && choices.length<5 && Number(older.split('-')[0])>clock()-recent);
  }
  function expire() {
    const now=clock();
    if (choices.some(row=>row.ts<=now-recent)) suggest();
  }
  function trim(bound) {
    for (const id of links.keys()) if (!bound || earlier(id,bound)) forget(id);
  }
  function reset() {bindings=[];previous='';close();resetJump();}
  return {decorate,refs,expire,trim,mutesChanged,forget,reset,resetJump,refresh,needHistory,key,jump};
}
