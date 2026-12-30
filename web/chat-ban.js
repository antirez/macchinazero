// The server sends a tally and the viewer's own status, never a voter list.
const $=id=>document.getElementById(id);
export function banVotes({rows,muted,enqueue,closePicker,replies,clock}) {
  const box=$('chat-ballot'), dialog=$('ban-confirm'), vote=$('ballot-support');
  const source=$('ballot-line'), title=$('ballot-title'), status=$('ballot-status');
  const me=$('self').querySelector('span').textContent;
  let current, pending=false, stage;

  function confirmVote(target,op,id) {
    if (pending || dialog.open) return;
    stage={op,id};
    $('ban-title').textContent=/*t:vote_ban*/'Ban @'+target+/*t:vote_end*/' from Home chat for 1 hour?';
    $('ban-rule').textContent=op==='request-ban'
      ?/*t:vote_intro*/'This starts a two-minute vote. A majority of active pass holders must agree, with at least two votes. Your vote counts immediately.'
      :/*t:vote_scope*/'This affects Home chat only. Your vote counts immediately.';
    dialog.showModal();
  }
  $('ban-cancel').onclick=()=>dialog.close();
  $('ban-yes').onclick=()=>{
    if (!stage || pending) return;
    dialog.close();
    pending=enqueue(stage);
    vote.disabled=pending;
    stage=null;
  };
  function addAction(pickerAction,row) {
    if (row.name===me || current || pending) return;
    const b=pickerAction('ban-action','hammer',/*t:vote_propose*/'Propose Ban');
    b.setAttribute('aria-haspopup','dialog');
    b.setAttribute('aria-label',/*t:vote_target*/'Propose Ban for @'+row.name);
    b.dataset.hint=/*t:vote_help*/'Propose a one-hour Home chat ban for @'+row.name;
    b.onclick=()=>{
      if (!current && rows.has(row.id)) confirmVote(row.name,'request-ban',row.id);
      closePicker();
    };
  }
  vote.onclick=()=>{
    if (current && !current.Passed && current.Ends>clock()) confirmVote(current.Target,'support-ban',current.ID);
  };
  source.onclick=()=>replies.jump(source);
  function reset() {
    current=null;
    box.hidden=true;
    if (dialog.open) dialog.close();
  }
  function tick() {
    if (!current) return;
    const s=Math.ceil((current.Ends-clock())/1000);
    if (s<=0) {reset();return;}
    if (!current.Passed) $('ballot-clock').textContent=Math.floor(s/60)+':'+String(s%60).padStart(2,'0');
  }
  function update(page,older,participating) {
    const v=page.Ballot;
    if (dialog.open && (stage.op==='request-ban'
        ? v || !rows.has(stage.id) || rows.get(stage.id).removed
        : !v || v.ID!==stage.id || v.Passed || v.Voted || v.Late)) dialog.close();
    if (!v) {if (current) reset();return;}
    if (current?.ID!==v.ID || current.Passed!==v.Passed) {
      title.textContent=v.Passed ? '@'+v.Target+/*t:vote_banned*/' was banned from Home chat for 1 hour.'
        : /*t:vote_ban*/'Ban @'+v.Target+/*t:vote_duration*/' from chat for 1 hour?';
    }
    if (!current) $('picker').querySelector('.ban-action')?.remove();
    current=v;
    box.hidden=false;
    box.querySelector('.ballot-progress').hidden=v.Passed;
    source.hidden=v.Passed || muted.has(v.Target) || rows.get(v.Source)?.removed ||
      (!rows.has(v.Source) && (!older || Number(older.split('-')[0])<Number(v.Source.split('-')[0])));
    if (v.Passed) return;
    source.dataset.source=v.Source;
    $('ballot-count').textContent=v.Yes+' / '+v.Need+/*t:vote_count*/' votes';
    const note=v.Target===me?/*t:vote_block*/'You can’t vote on this':v.Voted?/*t:vote_voted*/'You voted':!participating?/*t:vote_read*/'Read only':v.Late?/*t:vote_late*/'For members present at the start':'';
    status.textContent=note;
    status.hidden=!note;
    vote.hidden=!!note;
    tick();
  }
  function done() {pending=vote.disabled=false;}
  return {addAction,update,tick,reset,done};
}
