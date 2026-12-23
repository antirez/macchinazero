import {subjects,portrait} from './portraits.js?v=1';
import {colors,decode,nearest,pixelize} from './pixel.js?v=1';

const form=document.querySelector('#avatar-editor');
const find=selector=>form.querySelector(selector);
const all=selector=>form.querySelectorAll(selector);
const trigger=document.querySelector('.edit-avatar');
const grid=find('#pixel-grid'), crop=find('#photo-crop');
const palette={c:form.dataset.c.split(' '),z:form.dataset.z.split(' ')};
const labs={c:colors(palette.c),z:colors(palette.z)};
const names={
  c:'Black White Red Cyan Purple Green Blue Yellow Orange Brown Pink Charcoal Gray Mint Lavender Silver',
  z:'Black Blue Red Magenta Green Cyan Yellow White Bright-blue Bright-red Bright-magenta Bright-green Bright-cyan Bright-yellow Bright-white'
};

const published=form.dataset.published || form.dataset.originalArt;
const original=form.dataset.draft || published;
const dialog=find('dialog');
const undo=[], redo=[];
let mode, pixels, ink=0, tool='pencil', mirror=false, cursor=119;
let photo, stroke, drag, load=0, pendingFrame;

function encode() {
  return mode+pixels.map(i=>i.toString(16)).join('');
}

function restore(art) {
  mode=art[0];
  pixels=Array.from(art.slice(1),c=>parseInt(c,16));
  showPalette();
  draw();
}

// Save one checkpoint per gesture, including an entire freehand stroke.
function commit(before) {
  if (before!==encode()) {
    undo.push(before);
    if (undo.length>64) undo.shift();
    redo.length=0;
  }
  draw();
}

function step(from,to) {
  if (!from.length || photo || stroke) return;
  to.push(encode());
  restore(from.pop());
}

function paint(canvas,art) {
  const ctx=canvas.getContext('2d'), size=canvas.width/16;
  for (let i=0;i<256;i++) {
    ctx.fillStyle='#'+palette[mode][art[i]];
    ctx.fillRect(i%16*size,(i>>4)*size,size,size);
  }
}

// The mask is a guide only. The square remains editable right to the edge.
function mask(ctx) {
  const n=ctx.canvas.width;
  ctx.beginPath();
  ctx.rect(0,0,n,n);
  ctx.arc(n/2,n/2,n/2,0,Math.PI*2);
  ctx.fillStyle='rgba(20,16,50,.62)';
  ctx.fill('evenodd');
}

function draw() {
  for (const preview of all('.preview')) paint(preview,pixels);
  const current=encode();
  find('[data-save]').disabled=current===original;
  find('[data-publish]').disabled=find('[data-restore]').disabled=current===published;
  if (photo) return;
  find('[data-undo]').disabled=!undo.length;
  find('[data-redo]').disabled=!redo.length;
  paint(grid,pixels);
  const ctx=grid.getContext('2d'), n=grid.width, size=n/16;
  ctx.fillStyle='#88879c66';
  for (let i=1;i<16;i++) {
    ctx.fillRect(0,i*size-1,n,2);
    ctx.fillRect(i*size-1,0,2,n);
  }
  mask(ctx);
  if (grid.matches(':focus-visible')) {
    for (const [inset,color] of [[2,'black'],[5,'white']]) {
      ctx.lineWidth=3;
      ctx.strokeStyle=color;
      ctx.strokeRect(cursor%16*size+inset,(cursor>>4)*size+inset,size-2*inset,size-2*inset);
    }
  }
}

function selectTool(next) {
  tool=next;
  for (const b of all('[data-tool]')) b.setAttribute('aria-pressed',b.dataset.tool===tool);
}

function selectInk(i) {
  ink=i;
  all('.inks button').forEach((b,j)=>b.setAttribute('aria-pressed',j===i));
  if (tool==='pick') selectTool('pencil');
}

function button(label,action) {
  const b=document.createElement('button');
  b.type='button';
  b.title=label;
  b.setAttribute('aria-label',label);
  b.onclick=action;
  return b;
}

function showPalette() {
  for (const b of all('[data-palette]')) b.setAttribute('aria-pressed',b.dataset.palette===mode);
  const swatches=find('.inks');
  swatches.replaceChildren();
  palette[mode].forEach((hex,i)=>{
    const b=button(names[mode].split(' ')[i].replace('-',' '),()=>selectInk(i));
    const swatch=document.createElement('canvas');
    swatch.width=swatch.height=1;
    const ctx=swatch.getContext('2d');
    ctx.fillStyle='#'+hex;
    ctx.fillRect(0,0,1,1);
    b.append(swatch);
    swatches.append(b);
  });
  selectInk(Math.min(ink,palette[mode].length-1));
  for (const b of all('.inks button')) b.disabled=!!photo;
  all('.creatures canvas').forEach((canvas,i)=>paint(canvas,portrait(subjects[i],mode)));
}

for (const subject of subjects) {
  const canvas=document.createElement('canvas');
  canvas.width=canvas.height=16;
  const b=button('Generate '+subject.toLowerCase(),()=>{
    const before=encode();
    do { pixels=portrait(subject,mode); } while (encode()===before);
    paint(canvas,pixels);
    commit(before);
  });
  b.append(canvas,subject);
  find('.creatures').append(b);
}

for (const b of all('[data-palette]')) b.onclick=()=>{
  const next=b.dataset.palette;
  if (mode===next) return;
  const before=encode();
  const map=labs[mode].map(color=>nearest(color,labs[next]));
  pixels=pixels.map(i=>map[i]);
  ink=map[ink];
  mode=next;
  showPalette();
  if (photo) updateCrop();
  else commit(before);
};

function fill(start) {
  const old=pixels[start], queue=[start];
  if (old===ink) return;
  while (queue.length) {
    const i=queue.pop();
    if (pixels[i]!==old) continue;
    pixels[i]=ink;
    if (i%16>0) queue.push(i-1);
    if (i%16<15) queue.push(i+1);
    if (i>=16) queue.push(i-16);
    if (i<240) queue.push(i+16);
  }
}

function mark(i) {
  if (tool==='pick') {selectInk(pixels[i]);return;}
  function apply(j) {
    if (tool==='fill') fill(j);
    else pixels[j]=ink;
  }
  apply(i);
  if (mirror) apply(i^15);
}

function cell(event) {
  const rect=grid.getBoundingClientRect();
  const index=f=>Math.max(0,Math.min(15,Math.floor(f*16)));
  return 16*index((event.clientY-rect.top)/rect.height)+index((event.clientX-rect.left)/rect.width);
}

// A release can be missed when focus moves outside the browser. End the
// gesture once, even if pointerup, cancellation and capture loss overlap.
function finishGesture() {
  if (!stroke && !drag) return;
  const canvas=stroke ? grid : crop;
  const id=stroke?.id ?? drag.pointerId;
  const finished=stroke;
  stroke=drag=null;
  if (canvas.hasPointerCapture(id)) canvas.releasePointerCapture(id);
  if (finished) commit(finished.before);
}

function endPointer(e) {
  if (stroke?.id===e.pointerId || drag?.pointerId===e.pointerId) finishGesture();
}

window.addEventListener('pointerup',endPointer,true);
window.addEventListener('pointercancel',endPointer,true);
window.addEventListener('blur',finishGesture);
document.addEventListener('visibilitychange',()=>{
  if (document.hidden) finishGesture();
});
grid.onlostpointercapture=crop.onlostpointercapture=endPointer;
// A new press (including a swatch or tool) ends any interrupted gesture.
form.addEventListener('pointerdown',e=>{
  if (e.isPrimary && e.button===0) finishGesture();
},true);

grid.onpointerdown=e=>{
  if (!e.isPrimary || e.button!==0) return;
  grid.setPointerCapture(e.pointerId);
  cursor=cell(e);
  stroke={id:e.pointerId,before:encode(),line:tool==='pencil'};
  mark(cursor);
  draw();
};
grid.onpointermove=e=>{
  if (stroke?.id!==e.pointerId) return;
  if (!(e.buttons & 1)) return finishGesture();
  if (!stroke.line) return;
  const end=cell(e);
  if (cursor===end) return;
  // Interpolate fast drags, which can skip several cells between events.
  const x=cursor%16, y=cursor>>4, dx=end%16-x, dy=(end>>4)-y;
  const n=Math.max(Math.abs(dx),Math.abs(dy));
  for (let i=1;i<=n;i++) mark(Math.round(y+dy*i/n)*16+Math.round(x+dx*i/n));
  cursor=end;
  draw();
};
grid.onfocus=grid.onblur=draw;
for (const b of all('[data-tool]')) b.onclick=()=>selectTool(b.dataset.tool);
find('[data-mirror]').onclick=e=>{
  mirror=!mirror;
  e.currentTarget.setAttribute('aria-pressed',mirror);
};
find('[data-clear]').onclick=()=>{
  const before=encode();
  pixels.fill(ink);
  commit(before);
};
function restoreDrawing(art) {
  const before=encode();
  restore(art);
  commit(before);
}
find('[data-default]').onclick=()=>restoreDrawing(form.dataset.originalArt);
find('[data-restore]').onclick=()=>restoreDrawing(published);
find('[data-publish]').onclick=()=>{
  finishGesture();
  if (photo) finishCrop(true);
  // A pending photo decode must never replace the drawing being confirmed.
  load++;
  find('output').textContent='';
  dialog.showModal();
};
find('[data-back]').onclick=()=>dialog.close();
find('[data-undo]').onclick=()=>step(undo,redo);
find('[data-redo]').onclick=()=>step(redo,undo);

const moves={ArrowRight:[1,0],ArrowLeft:[-1,0],ArrowUp:[0,-1],ArrowDown:[0,1]};
form.onkeydown=e=>{
  if (dialog.open) return;
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase()==='z' && !photo) {
    e.preventDefault();
    if (e.shiftKey) step(redo,undo); else step(undo,redo);
  }
};
grid.onkeydown=e=>{
  if (e.ctrlKey || e.metaKey || e.altKey || stroke) return;
  const key=e.key.toLowerCase();
  if (moves[e.key]) {
    const [dx,dy]=moves[e.key];
    const clamp=n=>Math.max(0,Math.min(15,n));
    cursor=clamp(cursor%16+dx)+16*clamp((cursor>>4)+dy);
  } else if (key===' ' || key==='enter') {
    const before=encode();
    mark(cursor);
    commit(before);
  } else if (key==='m') find('[data-mirror]').click();
  else if (['p','f','i'].includes(key)) selectTool({p:'pencil',f:'fill',i:'pick'}[key]);
  else return;
  e.preventDefault();
  draw();
};

// The crop is a temporary draft. Changing palette or zoom never resamples
// an already quantized image. Accepting it is a single undoable operation.
const file=find('[type=file]'), zoom=find('[data-zoom]'), light=find('[data-light]');
const contrast=find('[data-contrast]'), dither=find('[data-dither]');
const sample=document.createElement('canvas');
sample.width=sample.height=128;
const sampler=sample.getContext('2d',{willReadFrequently:true});

function updateCrop() {
  const bitmap=photo.bitmap, size=Math.min(bitmap.width,bitmap.height)/zoom.value;
  const limit=(v,max)=>Math.max(size/2,Math.min(max-size/2,v));
  photo.x=limit(photo.x,bitmap.width);
  photo.y=limit(photo.y,bitmap.height);
  for (const ctx of [crop.getContext('2d'),sampler]) {
    const n=ctx.canvas.width;
    ctx.fillStyle='white';
    ctx.fillRect(0,0,n,n);
    ctx.imageSmoothingQuality='high';
    ctx.drawImage(bitmap,photo.x-size/2,photo.y-size/2,size,size,0,0,n,n);
    if (ctx.canvas===crop) mask(ctx);
  }
  pixels=pixelize(sampler.getImageData(0,0,128,128).data,labs[mode],light.value/100,contrast.value/100,dither.checked);
  draw();
}

function pan(dx,dy) {
  const size=Math.min(photo.bitmap.width,photo.bitmap.height)/zoom.value;
  photo.x-=dx*size;
  photo.y-=dy*size;
  queueCrop();
}

function queueCrop() {
  if (!pendingFrame) pendingFrame=requestAnimationFrame(()=>{
    pendingFrame=null;
    updateCrop();
  });
}

crop.onpointerdown=e=>{
  if (!e.isPrimary || e.button!==0) return;
  crop.setPointerCapture(e.pointerId);
  drag=e;
};
crop.onpointermove=e=>{
  if (drag?.pointerId!==e.pointerId) return;
  if (!(e.buttons & 1)) return finishGesture();
  pan((e.clientX-drag.clientX)/crop.clientWidth,(e.clientY-drag.clientY)/crop.clientHeight);
  drag=e;
};
crop.onkeydown=e=>{
  if (!moves[e.key]) return;
  e.preventDefault();
  const [dx,dy]=moves[e.key];
  const divisor=e.shiftKey?128:32;
  pan(dx/divisor,dy/divisor);
};
for (const control of [zoom,light,contrast,dither]) control.oninput=queueCrop;
function cropMode(on) {
  form.classList.toggle('cropping',on);
  find('.crop-tools').hidden=find('.adjustments').hidden=!on;
  find('[data-default]').hidden=find('[data-cancel]').hidden=on;
  find('[data-use]').hidden=find('[data-discard]').hidden=!on;
  for (const b of all('.inks button')) b.disabled=on;
}

find('.import').onclick=()=>{
  finishGesture();
  file.click();
};
file.onchange=async ()=>{
  const selected=file.files[0], ticket=++load;
  file.value='';
  if (!selected) return;
  find('output').textContent='Reading photo…';
  try {
    const bitmap=await decode(selected);
    if (ticket!==load) {bitmap.close();return;}
    photo={bitmap,x:bitmap.width/2,y:bitmap.height/2,before:encode()};
    zoom.value=1;
    light.value=light.defaultValue;
    contrast.value=contrast.defaultValue;
    dither.checked=false;
    cropMode(true);
    updateCrop();
    crop.focus({preventScroll:true});
    find('output').textContent='';
  } catch (error) {
    if (ticket!==load) return;
    if (photo) finishCrop(false);
    find('output').textContent=error.message;
  }
};

function finishCrop(accept) {
  finishGesture();
  const before=photo.before;
  if (pendingFrame) {
    cancelAnimationFrame(pendingFrame);
    pendingFrame=null;
    if (accept) updateCrop();
  }
  photo.bitmap.close();
  photo=null;
  crop.getContext('2d').clearRect(0,0,crop.width,crop.height);
  sampler.clearRect(0,0,128,128);
  cropMode(false);
  if (accept) commit(before);
  else restore(before);
}
find('[data-use]').onclick=()=>finishCrop(true);
find('[data-discard]').onclick=()=>finishCrop(false);

function toggle(open) {
  if (!open) finishGesture();
  form.hidden=!open;
  trigger.setAttribute('aria-expanded',open);
  trigger.textContent=open?'Hide editor':'Edit avatar';
  if (!open) trigger.focus();
  if (open) form.scrollIntoView({block:'nearest'});
}
trigger.onclick=()=>toggle(form.hidden);
find('[data-cancel]').onclick=()=>{
  load++;
  undo.length=redo.length=0;
  restore(original);
  find('output').textContent='';
  toggle(false);
};
// Keep the draft in place on a conflict, network error or rate limit.
find('[data-save]').onclick=()=>saveAvatar(false);
form.onsubmit=e=>{
  e.preventDefault();
  if (dialog.open && e.submitter===find('[data-confirm]')) saveAvatar(true);
};

async function saveAvatar(publish) {
  if (form.inert) return;
  load++;
  if (publish) dialog.close();
  finishGesture();
  if (photo) finishCrop(true);
  if ((publish?published:original)===encode()) return;
  form.elements.art.value=encode();
  form.inert=true;
  trigger.disabled=true;
  try {
    const body=new URLSearchParams(new FormData(form));
    body.set('action',publish?'publish':'save');
    if (!publish) body.delete('caption');
    const response=await fetch(form.getAttribute('action'),{method:'POST',body});
    if (response.status===204) {
      location.replace(publish?'/parade?show=new':'/account?avatar=saved#avatar');
      return;
    }
    const doc=new DOMParser().parseFromString(await response.text(),'text/html');
    find('output').textContent=doc.querySelector('.notice')?.textContent || 'Could not save your avatar. Try again.';
  } catch {
    find('output').textContent='Connection interrupted. Check your profile before retrying.';
  }
  form.inert=false;
  trigger.disabled=false;
}
restore(original);
trigger.hidden=false;
function openFromProfile() {
  if (location.hash==='#avatar') toggle(true);
}
window.addEventListener('hashchange',openFromProfile);
openFromProfile();
if (new URLSearchParams(location.search).get('avatar')==='saved') {
  history.replaceState(null,'','/account');
  toast('Private draft saved');
}
