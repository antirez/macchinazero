// The file picker has no form name. Only the indexed drawing ever leaves
// the browser. Reject huge images before asking the platform to decode them.
function dimensions(data) {
  const view = new DataView(data);
  const u16 = i => view.getUint16(i);
  const u32 = i => view.getUint32(i);
  if (u32(0)===0x89504e47 && u32(4)===0x0d0a1a0a && u32(8)===13 && u32(12)===0x49484452) {
    return [u32(16),u32(20),'image/png'];
  }
  if (u16(0)===0xffd8) {
    // Skip JPEG segments up to the first baseline or progressive frame.
    for (let i=2;i+9<data.byteLength && view.getUint8(i)===0xff;) {
      if (view.getUint8(i+1)===0xff) {i++; continue;}
      const marker=u16(i), size=u16(i+2);
      if (size<2 || marker===0xffda || marker===0xffd9) break;
      if (marker>=0xffc0 && marker<=0xffc2) return [u16(i+7),u16(i+5),'image/jpeg'];
      i += size+2;
    }
  }
  return [];
}

export async function decode(file) {
  if (file.size>12*1024*1024) throw Error(/*t:choose_a_file_smaller_than_12_mb*/'Choose a file smaller than 12 MB.');
  if (file.size<24) throw Error(/*t:choose_a_valid_png_or_jpeg*/'Choose a valid PNG or JPEG.');
  const [w,h,type] = dimensions(await file.slice(0,1024*1024).arrayBuffer());
  if (!w || !h) throw Error(/*t:choose_a_valid_png_or_jpeg*/'Choose a valid PNG or JPEG.');
  if (w*h>25e6 || Math.max(w,h)>16384) throw Error(/*t:choose_a_smaller_photo_up_to_25*/'Choose a smaller photo, up to 25 megapixels.');
  try {
    const bitmap=await createImageBitmap(file.slice(0,file.size,type),{imageOrientation:'from-image'});
    if (bitmap.width*bitmap.height!==w*h) {
      bitmap.close();
      throw Error(/*t:inconsistent_dimensions*/'Inconsistent dimensions');
    }
    return bitmap;
  } catch {
    throw Error(/*t:could_not_read_that_photo_try_a*/'Could not read that photo. Try a different PNG or JPEG.');
  }
}

// Work in linear light when averaging. Measure color differences in Oklab
// (Björn Ottosson), so a numeric RGB step needn't mean the same for each hue.
const linear = Array.from({length:256},(_,i) => {
  const v=i/255;
  return v<=.04045 ? v/12.92 : ((v+.055)/1.055)**2.4;
});

function lab([r,g,b]) {
  const l=Math.cbrt(.41222147*r+.53633254*g+.05144599*b);
  const m=Math.cbrt(.21190350*r+.68069955*g+.10739696*b);
  const s=Math.cbrt(.08830246*r+.28171884*g+.62997870*b);
  return [.21045426*l+.79361779*m-.00407205*s,
    1.97799850*l-2.42859221*m+.45059371*s,
    .02590404*l+.78277177*m-.80867577*s];
}

export function colors(palette) {
  return palette.map(hex=>lab(hex.match(/../g).map(pair=>linear[parseInt(pair,16)])));
}

function distance(a,b) {
  return (a[0]-b[0])**2+(a[1]-b[1])**2+(a[2]-b[2])**2;
}

export function nearest(color, palette) {
  let index=0, best=Infinity;
  for (let i=0;i<palette.length;i++) {
    const d=distance(color,palette[i]);
    if (d<best) {best=d;index=i;}
  }
  return index;
}

// Detail-preserving downscaling, adapted from Weber et al. (2016).
// Each output cell sees 8 × 8 samples. Favor samples that stand out from
// the blurred neighborhood so features like pupils survive a large reduction.
function downscale(rgba) {
  const samples=Array.from({length:256},()=>[]);
  for (let y=0;y<128;y++) for (let x=0;x<128;x++) {
    const i=4*(y*128+x);
    samples[(y>>3)*16+(x>>3)].push([linear[rgba[i]],linear[rgba[i+1]],linear[rgba[i+2]]]);
  }
  const means=samples.map(cell=>[0,1,2].map(c=>cell.reduce((a,p)=>a+p[c],0)/64));
  return samples.map((cell,i)=>{
    const guide=[0,0,0], sum=[0,0,0];
    for (let y=-1;y<=1;y++) for (let x=-1;x<=1;x++) {
      const row=Math.min(15,Math.max(0,(i>>4)+y));
      const col=Math.min(15,Math.max(0,(i%16)+x));
      const weight=(x===0?2:1)*(y===0?2:1)/16;
      for (let c=0;c<3;c++) guide[c] += means[row*16+col][c]*weight;
    }
    const center=lab(guide);
    let total=0;
    for (const p of cell) {
      const weight=(distance(lab(p),center)+.0001)**.35;
      total+=weight;
      for (let c=0;c<3;c++) sum[c]+=weight*p[c];
    }
    return lab(sum.map(v=>v/total));
  });
}

// Stretch low-contrast portraits gently. Ignore the clipped corners and
// the most extreme highlights and shadows when measuring the tonal range.
export function pixelize(rgba,palette,light,contrast,dither) {
  const pixels=downscale(rgba);
  const levels=pixels.filter((_,i)=>(i%16-7.5)**2+((i>>4)-7.5)**2<64)
    .map(p=>p[0]).sort((a,b)=>a-b);
  const low=levels[5], high=levels[levels.length-6];
  const gain=Math.max(1,Math.min(1.6,.76/(high-low || 1)));
  const mid=(low+high)/2;
  // A bounded unsharp mask in lightness keeps eyes and fine outlines
  // legible. A small chroma boost compensates for averaging mixed colors.
  const tone=pixels.map(p=>p[0]);
  pixels.forEach((p,i)=>{
    const x=i%16, y=i>>4;
    let sum=0, n=0;
    for (let dy=-1;dy<=1;dy++) for (let dx=-1;dx<=1;dx++) {
      if (x+dx<0 || x+dx>=16 || y+dy<0 || y+dy>=16) continue;
      sum+=tone[i+dx+16*dy];
      n++;
    }
    const detail=Math.max(-.18,Math.min(.10,.9*(p[0]-sum/n)));
    p[0]=((p[0]+detail-mid)*gain+mid-.58)*contrast+.58+light;
    p[1]*=1.15;
    p[2]*=1.15;
  });
  const result=[];
  // Serpentine Floyd–Steinberg. Dampen the error to avoid noisy faces.
  for (let y=0;y<16;y++) {
    const step=y%2 ? -1 : 1;
    for (let x=step===1?0:15; x>=0 && x<16; x+=step) {
      const i=y*16+x, p=pixels[i];
      result[i]=nearest(p,palette);
      if (!dither) continue;
      const chosen=palette[result[i]];
      for (const [dx,dy,n] of [[step,0,7],[-step,1,3],[0,1,5],[step,1,1]]) {
        if (x+dx<0 || x+dx>=16 || y+dy>=16) continue;
        const next=pixels[i+16*dy+dx];
        next[0]+=(p[0]-chosen[0])*n*.76/16;
      }
    }
  }
  return result;
}
