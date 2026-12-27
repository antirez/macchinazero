// Nothing leaves the browser until Send. Keep only the resized JPEG while
// composing, and a small canvas so previews need no blob: or data: CSP rule.
export function chatImages({keep,error,canAttach}) {
  const $=id=>document.getElementById(id);
  const input=$('image-file'), tray=$('attachment'), canvas=tray.querySelector('canvas');
  const viewer=$('photo-viewer'), photo=viewer.querySelector('img');
  const revealed=new Set(); // Survives a rebuilt history, not a reload.
  let file=null, preparing=false;

  function clear() {
    file=null;
    tray.hidden=true;
    canvas.width=canvas.height=0;
  }
  function fit(canvas,w,h,limit) {
    const scale=Math.min(1,limit/Math.max(w,h));
    canvas.width=Math.max(1,Math.round(w*scale));
    canvas.height=Math.max(1,Math.round(h*scale));
    const ctx=canvas.getContext('2d',{alpha:false});
    ctx.imageSmoothingQuality='high';
    return ctx;
  }
  async function attach(source) {
    if (!source || preparing || !canAttach()) return;
    if (source.size>20*1024*1024) return error(/*t:chat_image_size*/'Choose an image up to 20 MB.');
    clear();
    preparing=true;
    $('attach').disabled=$('send').disabled=true;
    $('attachment-label').textContent=/*t:chat_preparing*/'Preparing…';
    $('attachment-size').textContent='';
    $('detach').hidden=true;
    canvas.hidden=true;
    keep(()=>{tray.hidden=false;});
    error('');
    const output=document.createElement('canvas');
    try {
      const bitmap=await createImageBitmap(source,{imageOrientation:'from-image'});
      try {
        const ctx=fit(output,bitmap.width,bitmap.height,1024);
        ctx.fillStyle='#fff';
        ctx.fillRect(0,0,output.width,output.height);
        ctx.drawImage(bitmap,0,0,output.width,output.height);
      } finally {
        bitmap.close();
      }
      for (const quality of [.94,.82,.65,.45]) {
        const blob=await new Promise(resolve=>output.toBlob(resolve,'image/jpeg',quality));
        if (!blob || blob.size>480*1024) continue;
        file=new File([blob],'chat.jpg',{type:'image/jpeg'});
        const ctx=fit(canvas,output.width,output.height,160);
        ctx.drawImage(output,0,0,canvas.width,canvas.height);
        $('attachment-size').textContent=output.width+' × '+output.height;
        $('attachment-label').textContent=/*t:chat_attached*/'Image attached';
        keep(()=>{canvas.hidden=$('detach').hidden=false;});
        return;
      }
    } catch {
      // The decoder can reject unsupported or corrupt files.
    } finally {
      output.width=output.height=0;
      preparing=false;
      $('attach').disabled=$('send').disabled=false;
      if (!file) keep(clear);
    }
    error(/*t:chat_bad_image*/'Could not read this image. Try a JPEG, PNG or WebP file.');
  }
  $('attach').onclick=()=>input.click();
  input.onchange=()=>{
    attach(input.files[0]);
    input.value='';
  };
  $('detach').onclick=()=>keep(clear);
  function accept(event,transfer) {
    const files=transfer.files;
    if (!files.length) return;
    event.preventDefault();
    if (files.length!==1) return error(/*t:chat_one_image*/'Attach one image at a time.');
    attach(files[0]);
  }
  $('draft').addEventListener('paste',e=>{
    if (e.clipboardData?.files.length) accept(e,e.clipboardData);
  });
  document.addEventListener('dragover',e=>{
    if (e.dataTransfer.types.includes('Files')) e.preventDefault();
  });
  document.addEventListener('drop',e=>accept(e,e.dataTransfer));

  // Reserve the thumbnail's space before loading. The full URL is only
  // requested by an explicit click or keyboard activation. A sensitive picture
  // starts blurred, and its first activation only reveals it.
  function show(row,line) {
    const button=document.createElement('button');
    button.className='chat-photo';
    button.setAttribute('aria-haspopup','dialog');
    const thumb=new Image();
    const scale=Math.min(1,176/line.Width,116/line.Height);
    thumb.width=Math.max(1,Math.round(line.Width*scale));
    thumb.height=Math.max(1,Math.round(line.Height*scale));
    thumb.loading='lazy';
    thumb.decoding='async';
    thumb.alt=/*t:chat_enlarge*/'Enlarge image from @'+row.name;
    thumb.src='/chat/image/'+line.ID;
    button.append(thumb);
    button.setAttribute('aria-label',thumb.alt);
    if (line.Sensitive && !revealed.has(line.ID)) {
      const cover=document.createElement('span'), note=document.createElement('span'), action=document.createElement('b');
      cover.className='cover';
      note.textContent=/*t:chat_maybe_sensitive*/'Maybe sensitive';
      action.textContent=/*t:chat_show*/'Show';
      cover.append(note,action);
      button.append(cover);
      button.classList.add('sensitive');
      button.setAttribute('aria-label',/*t:chat_show_sensitive*/'Maybe sensitive. Show image from @'+row.name);
    }
    button.onclick=()=>{
      if (button.classList.contains('sensitive')) {
        revealed.add(line.ID);
        button.classList.remove('sensitive');
        button.lastChild.remove();
        button.setAttribute('aria-label',thumb.alt);
        return;
      }
      viewer.dataset.id=row.id;
      $('photo-author').textContent='@'+row.name;
      $('photo-size').textContent=line.Width+' × '+line.Height;
      photo.alt=line.Text || /*t:chat_photo_by*/'Image from @'+row.name;
      photo.width=line.Width;
      photo.height=line.Height;
      photo.src=thumb.src+'?full=1';
      viewer.showModal();
    };
    row.el.append(button);
  }
  $('photo-close').onclick=()=>viewer.close();
  viewer.onclick=e=>{if (e.target===viewer) viewer.close();};
  viewer.onclose=()=>{photo.removeAttribute('src');photo.alt='';delete viewer.dataset.id;};
  photo.onerror=()=>{
    if (!viewer.open) return;
    viewer.close();
    error(/*t:chat_image_gone*/'This image is unavailable.');
  };
  return {
    show,clear,viewer,
    get file(){return file;},
    get preparing(){return preparing;}
  };
}
