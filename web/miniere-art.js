// Miniere's 480 x 240 world. Draw static strata once, then composite
// the moving cable, lava, crews and projectiles on whole pixels.
const W=480, H=240, ink='#130f29';
let c;
const {floor,round,sin,cos,abs,sqrt,PI}=Math;
function layer(w=W,h=H) {
  const el=document.createElement('canvas');
  el.width=w; el.height=h;
  c=el.getContext('2d'); c.imageSmoothingEnabled=false;
  return el;
}
function rng(seed) {
  return n=>{seed=(Math.imul(seed,1664525)+1013904223)>>>0;return floor(seed/4294967296*n);};
}
function box(x,y,w,h,color) {c.fillStyle=color;c.fillRect(round(x),round(y),round(w),round(h));}
function line(x,y,u,v,color,thick=1) {
  const count=Math.max(abs(round(x-u)),abs(round(y-v)),1);
  for(let i=0;i<=count;i++) box(x+(u-x)*i/count,y+(v-y)*i/count,thick,thick,color);
}
function disk(x,y,r,color) {
  r=round(r);
  for(let j=-r;j<=r;j++){
    const d=floor(sqrt(r*r-j*j));
    box(x-d,y+j,2*d+1,1,color);
  }
}
function glow(x,y,r,color) {
  const g=c.createRadialGradient(x,y,0,x,y,r);
  g.addColorStop(0,color);g.addColorStop(1,color.slice(0,7)+'00');
  box(x-r,y-r,2*r,2*r,g);
}
function sprite(rows,pal,x,y) {
  rows.forEach((row,j)=>{for(let i=0;i<row.length;i++) if(pal[row[i]])box(x+i,y+j,1,1,pal[row[i]]);});
}
function star(x,y,n,color) {
  box(x-n,y,n*2+1,1,color);box(x,y-n,1,n*2+1,color);
  box(x,y,1,1,'#fffae1');
}

function sky() {
  const image=layer(), r=rng(981);
  const colors=['#19183d','#241c52','#332360','#462568','#5d2f73','#78367d','#963e80','#b94d7e','#d76280','#ed777d','#fa9177','#ffab76','#ffc982','#ffdb95'];
  for(let y=0;y<180;y++){
    const z=y/10, k=Math.min(colors.length-1,floor(z));
    box(0,y,W,1,colors[k]);
    if(y%10>7)for(let x=y%2;x<W;x+=y%10===8?4:2)box(x,y,1,1,colors[Math.min(k+1,13)]);
  }
  for(let i=0;i<170;i++){
    const x=r(W),y=r(77);
    box(x,y,1,1,['#8573af','#a68dbe','#dec8d1'][r(3)]);
  }
  for(const [x,y] of [[48,17],[368,30],[418,10],[105,9],[201,22],[22,49],[316,14],[451,42]])star(x,y,1,'#f8cbcd');
  // Sunset, with stepped edges and dark bands near the horizon.
  glow(240,110,122,'#ff7d3980');
  glow(240,109,66,'#ffb34e9a');
  for(let y=-39;y<=39;y++){
    const w=round(sqrt(39*39-y*y));
    if(y>4 && (y%6===1 || (y>18 && y%6===0)))continue;
    box(240-w,112+y,w*2,1,y<-17?'#fffbd9':y<-8?'#fff0ab':y<5?'#ffde82':y<16?'#ffbf6b':'#ff9674');
  }
  // Anvil clouds. The setting sun only catches the lower edges.
  for(const [cx,cy,w,h,color,rim] of [
    [6,46,74,14,'#48306f','#a54e87'],[449,54,94,12,'#713678','#d76a88'],
    [100,69,76,11,'#90387b','#f48783'],[30,84,86,17,'#773374','#fd8b76'],
    [375,82,84,8,'#be4d80','#ffa675'],[487,91,67,13,'#9b3d77','#ff9971'],
    [145,98,79,6,'#ed7976','#ffd084'],[314,100,60,7,'#eb7474','#ffcb88']
  ]){
    for(let i=0;i<24;i++){
      const x=cx-w+r(w*2),hh=1+floor((.2+.8*sin((x-cx+w)*PI/(2*w)))*r(h));
      const len=7+r(28);
      box(x,cy-hh,len,hh,color);
      box(x-3,cy-floor(hh*.6),len+7,Math.max(1,floor(hh*.6)),color);
      box(x,cy,len,1,rim);
    }
    for(let i=0;i<8;i++)box(cx-w+r(w*2),cy+2+r(5),5+r(31),1,rim);
  }
  // Receding volcanic ridges, scree and sunlit spurs.
  for(let j=0;j<4;j++){
    const [base,side,lit]=[['#c75d79','#e47679','#ffad7b'],['#95457a','#b2527b','#db6b80'],
      ['#573268','#703975','#9a4a79'],['#322453','#462a60','#643170']][j];
    const heights=[];
    for(let x=0;x<W;x++){
      const distance=abs(x-240)/240;
      const y=round(131+j*16-(19+9*j)*distance+9*sin(x*.047+j*7)+4*cos(x*.106-j)+2*sin(x*.27)+r(3));
      heights.push(y); box(x,y,1,H-y,base);
    }
    for(let x=0;x<W;x++){
      const d=x>240?-1:1;
      const y=heights[x];
      if(heights[x+d*4]>y+1){
        const h=2+r(19);
        line(x,y,x+d*h*.48,y+h,side,2);
        if(!r(4))line(x,y,x+d*2,y+5,lit);
      }
    }
  }
  // The headframes and foundry are silhouettes, separate from solid ground.
  for(let i=0;i<66;i++){
    const x=r(W),y=round(159-abs(x-240)*.08+r(14)),w=r(11)+5;
    box(x,y,w,42,'#392552');box(x-1,y,w+2,1,'#893e74');
    if(!r(4)){box(x+2,y-14,4,15,'#392552');box(x+1,y-14,6,2,'#482757');}
    for(let k=0;k<6;k++)box(x+r(w),y+3+r(17),1+r(2),1+r(2),r(3)?'#9a4270':'#ff9755');
  }
  for(const [x,y,n] of [[10,90,2],[120,120,1],[440,104,2],[351,128,1],[279,149,1]]) {
    const dark='#32204d',light='#723671';
    for(let j=0;j<5;j++){
      const a=y+j*n*9;
      line(x-6*n-j,a,x+6*n+j,a+9*n,dark,n);
      line(x+6*n+j,a,x-6*n-j,a+9*n,dark,n);
      box(x-7*n-j,a,15*n+j*2,n,dark);
    }
    for(const dir of [-1,1]){
      line(x+6*n*dir,y,x+12*n*dir,y+50*n,dark,2*n);
      line(x+6*n*dir,y,x+12*n*dir,y+50*n,light);
    }
    box(x-8*n,y-6*n,17*n,9*n,dark);
    box(x-9*n,y-7*n,19*n,2*n,dark);
    box(x-8*n,y-7*n,17*n,1,light);
    for(let i=-5;i<=5;i+=4) box(x+i*n,y-4*n,n*2,n*3,'#ffab69');
    line(x-3*n,y-7*n,x-3*n,y-14*n,dark,n);
    box(x-3*n,y-14*n,5*n,2*n,'#b33c5f');
    disk(x+4*n,y-7*n,4*n,dark);disk(x+4*n,y-7*n,3*n,light);disk(x+4*n,y-7*n,2*n,dark);
  }
  // Timber railway spanning the lower ravine.
  for(let x=0;x<W;x+=22){
    box(x,180,4,56,'#281937');
    line(x,183,x+21,207,'#281937',2);line(x+21,183,x,207,'#281937',2);
    box(x,174,1,6,'#382146');
  }
  box(0,179,W,4,'#291837');box(0,178,W,1,'#9c4659');box(0,175,W,1,'#352045');
  for(let i=0;i<55;i++)box(r(W),182+r(22),2,1,'#f58656');
  return image;
}

function cables(t) {
  // A pair of continuously circulating ore buckets.
  for(const [x1,y1,x2,y2,count] of [[-25,48,141,121,3],[346,124,505,49,3],[111,113,356,127,4]]){
    const y=x=>y1+(y2-y1)*x+sin(PI*x)*8;
    for(let x=x1;x<=x2;x++)box(x,y((x-x1)/(x2-x1)),1,1,'#342142');
    for(let i=0;i<count;i++){
      const p=((i/count+.08+t*.008)%1);
      const x=round(x1+(x2-x1)*p),v=round(y(p));
      box(x-2,v-1,4,2,'#261932');line(x,v,x,v+5,'#261932');
      box(x-5,v+4,10,3,'#22162f');box(x-4,v+7,8,2,'#22162f');
      box(x-4,v+5,8,1,'#91505b');box(x-2,v+6,1,2,'#d6755c');
    }
  }
}

// Fichi d’India. Grow each pad from the shoulder of an older one. Rasterize
// in the pad's local axes so even the leaning pads have hard pixel edges.
function pricklyPear(x,y,size,seed){
  const r=rng(seed);
  const sage=['#20374a','#235649','#538c4e','#91bf54','#e1e984'];
  const jade=['#1b3345','#1c5e56','#2f8866','#64ba70','#b9e789'];
  const fruit=[['#862246','#e43d50','#ff9462'],['#9c3938','#f57b34','#ffdf62'],['#722148','#da3268','#ff8c95']];
  const ripe=r(fruit.length),mirror=r(2)?1:-1;
  function fig(u,v){
    const [a,b,d]=fruit[r(4)?ripe:(ripe+1)%3];
    box(u-2,v-4,5,4,ink);box(u-1,v-5,3,5,ink);
    box(u-1,v-4,3,4,a);box(u-1,v-4,2,3,b);box(u-1,v-4,1,1,d);
    box(u,v-5,1,1,'#ffe59c');
  }
  function pad(u,v,angle,len,terminal){
    const h=round(len),w=Math.max(2,h*(.295+r(9)*.01));
    const dx=sin(angle),dy=-cos(angle),bend=r(7)*.23-.7;
    const pal=r(3)?jade:sage,cells=[];
    for(let j=-h-1;j<=w+1;j++)for(let i=-h-1;i<=h+1;i++){
      const t=(dx*i+dy*j)/h;
      if(t<=0||t>=1)continue;
      // A narrow neck, full cheeks and a little asymmetry.
      const radius=w*sqrt(4*t*(1-t))*(.68+.54*t);
      const side=(-dy*i+dx*j-bend*sin(PI*t))/radius;
      if(abs(side)>1)continue;
      const lit=.66*t-.36*side-.14*abs(side);
      let shade=lit<.03?0:lit<.25?1:lit<.49?2:lit<.72?3:4;
      if(t>.87)shade=4;
      const thorn=(i+j*2+32)%4===0&&(j+30)%3===0;
      cells.push([u+i,v+j,thorn?(shade>2?pal[1]:'#e4eb94'):pal[shade]]);
      box(u+i-1,v+j-1,3,3,ink);
    }
    for(const [a,b,color] of cells)box(a,b,1,1,color);
    function joint(t,side=0){
      return [u+round(dx*h*t-dy*w*side),v+round(dy*h*t+dx*w*side)];
    }
    if(terminal&&r(5)){
      fig(...joint(.92));
      if(h>=9&&!r(3))fig(...joint(.72,angle>0?-1:1));
    }
    return joint;
  }
  const length=Math.max(7,round(size/(size>=24?2.8:2.1)));
  const lean=(r(5)-2)*.14;
  const trunk=pad(x,y+1,lean,length+1,false);
  const tall=size>=24;
  const stem=pad(...trunk(.88),lean+mirror*(.1+r(5)*.11),length,!tall);
  for(const sign of [-mirror,mirror]){
    if(sign===mirror&&!r(4))continue;
    const a=sign*(.73+r(6)*.12),fork=tall&&sign===-mirror;
    const arm=pad(...trunk(.5+r(3)*.1,sign*.55),a,length+r(3)-1,!fork);
    if(fork)pad(...arm(.87),a*.45,Math.max(6,length-1),true);
  }
  if(tall){
    pad(...stem(.85),lean+(r(7)-3)*.18,length,true);
    if(r(2))pad(...stem(.62,mirror*.55),mirror*1.1,length-1,true);
  }
}

function titleRidge(rock,seed) {
  const ground=rock.map(column=>column[0]??H);
  const image=layer(),r=rng(seed);
  // Draw independent stone polygons on a separate layer. Clip to the actual
  // collision surface after carving, including along vertical crater walls.
  box(0,0,W,H,'#211934');
  for(let j=0;j<1500;j++){
    const x=r(W),y=r(H),w=3+r(19),h=2+r(11);
    const color=['#30203e','#251935','#221731','#392448','#19142c','#312043'][r(6)];
    for(let dy=0;dy<h;dy++){
      const cut=dy<3?3-dy:Math.max(0,dy-h+4);
      box(x+cut,y+dy,w-cut,1,color);
      if(!dy)box(x+cut,y,w-cut,1,'#482b4c');
    }
  }
  for(let i=0;i<1900;i++){
    const x=r(W),y=r(H);
    if(!r(13)){
      for(let j=0;j<5;j++){
        const a=x+r(11)-5,v=y+r(7)-3;
        box(a,v,2,2,'#7c3d4c');box(a,v,1+r(2),1,r(2)?'#ffb450':'#da7346');
      }
    } else box(x,y,r(3)+1,1,r(2)?'#4c2b50':'#130f26');
  }
  // Little adits with braced beams, rails, hoist chains and hanging lamps.
  for(const x of [18,116,331,425]){
    const y=Math.max(ground[x+14]+29,197);
    box(x,y,38,27,ink);
    box(x+3,y+1,31,20,'#100d23');
    for(let i=0;i<3;i++){
      const bx=x+i*17;
      box(bx,y,4,22,'#553042');box(bx,y,1,22,'#b2594c');
      line(bx+1,y+7,bx+7,y,'#7e4041',2);
      line(bx+14,y,bx+17,y+5,'#713944',2);
      box(bx,y,18,3,'#764044');box(bx,y,18,1,'#bc6150');
    }
    box(x-4,y+21,46,1,'#e98551');box(x-4,y+22,46,2,'#573046');
    for(let b=0;b<10;b++)box(x+b*4,y+23,2,2,'#311c35');
    box(x+11,y+3,1,4,'#d47044');box(x+10,y+7,3,4,'#ff7637');
    box(x+11,y+7,1,3,'#fff093');glow(x+11,y+9,13,'#ff763854');
  }
  // Every interval can have a walkable top and a blasted underside. Paint
  // exposed strata first, then clip to the same holes used by the server.
  for(let x=0;x<W;x++){
    const col=rock[x];
    for(let i=0;i<col.length;i+=2){
      const y=col[i],z=col[i+1];
      const d=4+r(6);
      box(x,y,1,d+6,'#442241');box(x,y,1,d+1,'#6e3443');box(x,y,1,d-2,'#a95043');
      if(!r(4))box(x,y+3+r(4),1,2,'#ff9855');
      const wild=abs(y-(rock[Math.max(0,x-3)][i]??H))>7;
      if(!wild){
        box(x,y,1,3+r(3),'#245054');box(x,y,1,2+r(2),'#398567');
        box(x,y,1,1+r(2),'#81c865');box(x,y,1,1,r(2)?'#ffee88':'#c3da67');
        if(!r(16)){
          const len=r(13)+4;
          box(x,y+1,1,len,'#245858');for(let j=2;j<len;j+=3)box(x,y+j,1,2,'#58925e');
        }
      } else box(x,y,1,2,'#e1804d');
      if(z<H){
        box(x,z-5,1,5,'#4e283f');box(x,z-3,1,3,'#863948');
        box(x,z-1,1,1,r(2)?'#fd9959':'#cb5b48');
      }
    }
    let from=0;
    for(let i=0;i<col.length;i+=2){
      c.clearRect(x,from,1,col[i]-from);
      from=col[i+1];
    }
    c.clearRect(x,from,1,H-from);
    if(col.length&&!r(5))box(x,col[0]-1-r(2),1,2,'#9ac85d');
  }
  for(const [x,h] of [[10,18],[29,34],[108,20],[123,16],[359,17],[376,20],[451,31],[470,18]]){
    pricklyPear(x,ground[x],h,seed+x*7919);
  }
  return image;
}

// A helmet lamp, a pair of safety goggles and a scarf are all that peek
// out of the mine suit. In the title scene the same sprites are drawn 3x.
const suit=[
'       #######       ',
'     ##hhhhhha##     ',
'    #hwwhhaaaaab#    ',
'   #hwhahhaacccbb#   ',
'   #hhaahhaacbbbbb#  ',
'  #hhaachhabb#####b# ',
'  #aaacchaab#owwwo## ',
'  #abbcbaabb#wwwww## ',
' ##ccccccccb#owwwo## ',
'#haaaaaaaaaaa#####aa#',
' #bbbbbbbbbbbbbbbbb# ',
'  ###vvv###########  ',
'  #ccc##wtttg#wtgg#  ',
'  #occ##ttggv#tggv#  ',
'  #bcc##ggvvv#gvvv#  ',
'   #cc#############  ',
'    #bvvoovvvvvoo#   ',
'   ##ssrrrrrrrrr#    ',
'  #cc#sssssrrrss#    ',
'  #vv#avaavvaaav#    ',
'  #gc#bbbbbbhbbb#    ',
'   ##caaccccccca#    ',
'    #ccc###ccccc#    ',
'   #vvvoo##vvvooo#   ',
'   ####### #######   '];
const colors=[['#ffdc52','#e88b22','#9b4726','#fff691','#e74638','#91273c'],['#4cd5fa','#2587c1','#2d457f','#c3fff4','#ac65ff','#672f98']];
function equipment(w,accent){
  if(w===1){
    sprite(['       ##','      #h#','     #yh#','##  #hy# ','#hhhyy#  ',' #yyb#   ','  ###    '],
      {'#':ink,h:'#fffb96',y:'#ffce33',b:'#cd6327'},6,-7);
  }else if(w===4||w===5){
    const cold=w===5;
    disk(10,0,6,ink);disk(10,0,4,cold?'#cb75fb':'#719942');
    if(cold){disk(10,0,3,ink);star(10,0,1,'#beffff');}
    else{
      box(9,-7,4,3,ink);box(10,-6,3,1,'#fbc966');box(7,-2,7,2,'#cedd60');
      box(9,-4,1,9,'#354753');box(6,1,9,1,'#354753');
    }
  }else if(w===3||w===7){
    // Radio for the two air drops.
    box(6,-6,9,12,ink);box(12,-13,2,8,ink);box(12,-13,2,2,'#ff7461');
    box(7,-5,7,9,'#665a78');box(8,-4,5,3,'#70ffe6');box(8,1,5,2,ink);
  }else if(w===2){
    box(0,-3,19,6,ink);box(2,-2,16,1,'#e1dded');box(2,0,16,2,'#655978');
    box(5,2,8,3,ink);box(6,2,6,2,'#cf7340');
  }else if(w===6){
    box(0,-4,13,9,ink);box(2,-3,9,6,'#7c4cba');
    for(let i=3;i<11;i+=3)box(i,-2,1,4,'#e497fd');
    for(const y of [-3,1]){box(11,y,12,3,ink);box(11,y+1,11,1,'#83ecfb');}
  }else{
    box(1,-3,16,7,ink);box(2,-2,14,5,'#4d4865');
    box(4,-2,12,1,'#b7aec0');box(6,-1,10,1,'#787696');
    box(13,-4,5,9,ink);box(14,-3,2,7,'#777086');
    box(14,-3,2,1,'#d7c6ba');box(5,-3,2,7,ink);
    box(2,-1,3,3,accent);
  }
}
function miner(x,y,team,t,dir,zoom,angle,weapon,active,walk=0) {
  const [a,b,d,h,r,s]=colors[team];
  const pal={'#':ink,a,b,c:d,h,r,s,w:'#fff9cf',o:'#ffc474',g:'#327088',t:'#7af2ea',v:'#332a4d'};
  c.save();c.translate(round(x),round(y));c.scale(dir*zoom,zoom);
  const bob=sin(t*3+x)>.55?1:0;
  if(team===1){box(-4,-26,8,2,ink);box(-3,-25,6,2,h);}
  // Scarf, boots, barrel, elbow.
  for(let i=0;i<10;i++)box(-6-i,-8+bob+round(sin(t*4+i*.5)),1,3,i<8?r:s);
  if(walk<0)c.rotate(.21);
  if(walk){
    const stride=walk<0?4:round(sin(walk*.61)*3);
    for(const side of [-1,1]){
      const u=side*(4+stride)-3,v=walk<0?side*2:Math.min(0,side*stride);
      box(u,v-5,7,5,ink);box(u+1,v-4,5,2,d);box(u+4,v-3,3,2,'#ffc474');
    }
    c.translate(0,walk<0?-1:-abs(round(sin(walk*.61)*1.5)));
  }
  sprite(walk?suit.slice(0,22):suit,pal,-10,-25+bob);
  glow(6,-19+bob,7,'#fff49a66');
  if(team===1) {box(-12,-19,4,9,ink);box(-11,-18,2,7,b);box(-10,-17,1,5,a);}
  c.save();c.translate(2,-10+bob);
  c.rotate(-angle*dir*PI/180+(dir<0?PI:0));
  if((active&&walk>=0)||zoom>1)equipment(weapon,r);
  c.restore();
  box(-4,-9+bob,8,6,ink);box(-3,-8+bob,6,4,d);box(-3,-8+bob,5,2,b);box(-2,-8+bob,3,1,a);
  c.restore();
}
// The detailed miner sprite is 25 pixels tall, eight simulation units.
export const names=['Ada','Tito','Nina','Rame','Vega','Ivo','Zeta','Blu'];
function crewMember(i,x,y,hp,t,angle,weapon,active,walk,zoom,aiming,power,anchor,facing){
  const dir=facing??(angle>90?-1:1),team=i>>2;
  const [a,,,h]=colors[team];
  if(anchor){
    // Lean from the harness. Keep the line clear of the nameplate.
    const tilt=Math.atan2(anchor[0]-x,y-4-anchor[1]);
    c.save();c.translate(x,y-4);c.rotate(.55*tilt);
    miner(0,4,team,t,facing??(tilt<0?-1:1),.32,0,8,false);
    c.rotate(.45*tilt);
    box(-1,-2,2,2,ink);box(-1,-2,2,1,'#ffcb71');
    c.restore();
    return;
  }
  miner(x,y,team,t,dir,.32,angle,weapon,active&&weapon<8,walk);
  if(zoom<.65)return;
  c.save();
  c.translate(x,y);c.scale(.5,.5);
  c.translate(0,-18);
  c.scale(zoom,zoom);
  c.translate(0,18);
  c.font='10px Miniera,monospace';c.textAlign='center';
  const w=Math.ceil(c.measureText(names[i]).width/2)+3;
  // Move the nameplate aside for a steep shot.
  const across=aiming&&angle>48&&angle<132;
  const lo=w-2*x/zoom,hi=2*(W-x)/zoom-w;
  let at=across?-dir*(w+6):0;
  if(at<lo||at>hi)at=-at;
  at=Math.max(lo,Math.min(at,hi));
  if(active)box(at-w-1,-41,w*2+2,14,ink);
  box(at-w,-40,w*2,12,active?a:'#100d21');box(at-11,-29,22,11,'#100d21');
  box(at-w,-40,w*2,1,a);
  c.fillStyle=active?ink:h;c.fillText(names[i],at,-31);
  c.fillStyle='#fffbde';c.fillText(String(hp),at,-20);
  if(active&&power){
    // Charge in place of the arrow, so the player can watch the barrel.
    const left=at-20;
    box(left-2,-51,44,10,ink);
    for(let i=0;i<10;i++){
      const color=i<5?'#8ce89b':i<8?'#ffd656':'#ff7754';
      box(left+i*4,-49,3,6,'#3a3352');
      const width=Math.min(3,round((power-10*i)*.3));
      if(width>0)box(left+i*4,-49,width,6,color);
    }
  }else if(active){
    const py=-52+round(sin(t*6)*2),px=at;
    box(px-4,py-6,9,7,ink);
    for(let j=0;j<9;j++)box(px-8+j,py-1+j,17-2*j,1,ink);
    for(let j=0;j<7;j++)box(px-6+j,py+j,13-2*j,1,a);
    box(px-3,py-5,7,6,a);
    box(px-3,py-5,7,1,h);
  }
  c.restore();
}

// The mine face is a cross section. Beds of angular sandstone alternate
// with dark slate and veins of ore.
function quarry(b,original){
  const image=layer(W*2,H*2),r=rng(b.Seed),rock=b.Rock;
  c.scale(2,2);
  const stone=['#341c34','#54243a','#76323b','#954237','#b55b40','#d47a45','#f4ac63'];
  box(0,0,W,H,stone[1]);
  // Use broken, inclined courses, lit from above and left.
  for(let y=0;y<H+12;y+=10){
    for(let x=-10;x<W;){
      const w=6+r(19),h=5+r(7),slope=r(9)-4;
      const v=y+round(sin(x/31)*4+sin(x/12)*2)+r(4);
      const shade=2+r(3)-(v>179?1:0);
      for(let j=0;j<w;j++){
        const d=2*j/w-1,k=sqrt(1-d*d);
        const mid=v+round(d*slope),a=mid-floor(k*h*.45),z=mid+floor(k*h*.52);
        box(x+j,a,1,z-a+2,stone[0]);
        box(x+j,a,1,z-a,stone[shade-1]);
        box(x+j,a,1,Math.max(1,mid-a),stone[shade]);
        if(j>2&&j<w*.66)box(x+j,a,1,1,stone[shade+1]);
      }
      x+=w+1+r(3);
    }
  }
  for(let n=0;n<640;n++){
    const x=r(W),y=r(H);
    if(!r(7)){
      for(let k=0;k<6;k++){
        const xx=x+r(11)-5,yy=y+r(6)-3;
        box(xx,yy,2,2,'#67263b');box(xx,yy,1+r(2),1,r(2)?'#ffb548':'#f08436');
      }
    }else box(x,y,1+r(3),1,stone[r(4)]);
  }
  // Fine fractures and copper flecks on the half-unit pixel grid.
  c.save();c.scale(.5,.5);
  const grains=rng(b.Seed^1783);
  for(let i=0;i<3200;i++){
    const x=grains(W*2),y=grains(H*2);
    const n=1+grains(5);
    box(x,y,n,1,'#290f2555');
    if(i%3===0)box(x+1,y+1,n-1,1,'#ffc58666');
    if(i%19===0){
      box(x-1,y+1,2,2,'#382037');
      box(x-1,y,2,1,'#f28a46');box(x,y,1,1,'#ffe7a4');
    }
  }
  c.restore();
  for(let x=0;x<W;x++){
    const col=rock[x];
    // A crater changes the number of spans. Keep the grass on every
    // other column independent of how many random draws this one needs.
    const r=rng(b.Seed^Math.imul(x+1,0x85ebca6b));
    let last=0;
    for(let j=0;j<col.length;j+=2){
      const y=col[j],end=col[j+1];
      c.clearRect(x,last,1,y-last);last=end;
      const depth=end-y;
      if(end<H){
        box(x,Math.max(y,end-4-r(3)),1,Math.min(6,depth),'#391b32');
        box(x,end-2,1,2,'#692d38');box(x,end-1,1,1,'#c45b42');
      }
      // Only the original ledges have grass. Fresh cuts expose a thin
      // clinker crust, so even a narrow tunnel stays readable after smoke.
      if(!original[x].includes(y)){
        box(x,y,1,Math.min(depth,4+r(2)),'#271932');
        box(x,y,1,Math.min(depth,2),'#62303a');
        box(x,y,1,1,r(6)?'#b25838':'#ffb453');
        continue;
      }
      const soil=Math.min(depth,5+r(3));
      box(x,y,1,soil,'#492137');box(x,y,1,Math.min(4,depth),'#254444');
      box(x,y,1,Math.min(3,depth),'#367c56');box(x,y,1,Math.min(2,depth),'#80bd58');
      box(x,y,1,1,r(3)?'#d5e66c':'#fff79a');
      if(!r(4))box(x,y-1-r(2),1,2,r(2)?'#b1d15a':'#6caa58');
      if(!r(17))box(x,y+1,1,Math.min(depth-1,4+r(6)),'#476d47');
    }
    c.clearRect(x,last,1,H-last);
  }
  c.save();c.scale(.5,.5);
  for(let x=0;x<W;x++){
    const grass=rng(b.Seed^Math.imul(x+3,0x793145));
    for(let i=0;i<rock[x].length;i+=2){
      if(!original[x].includes(rock[x][i]))continue;
      const y=rock[x][i]*2;
      if(grass(3))box(x*2+grass(2),y-grass(3),1,2,grass(2)?'#ffe697':'#aadb62');
      if(!grass(3))box(x*2,y+2,1,1+grass(2),'#508f47');
    }
  }
  c.restore();
  // Rim light on steep cuts that have no upward-facing pixels.
  const inside=(x,y)=>rock[x].some((v,i,a)=>!(i%2)&&v<=y&&a[i+1]>y);
  for(let x=1;x<W-1;x++){
    const col=rock[x];
    for(let j=0;j<col.length;j+=2){
      for(let y=col[j]+2;y<col[j+1]-1;y++){
        if(!inside(x-1,y)||!inside(x+1,y))box(x,y,1,1,'#df8051');
      }
    }
  }
  // Lamps and timber props in true openings give the cliffs a human scale.
  // They sit behind the playable layer and are never collision surfaces.
  for(let x=14;x<W-18;x+=9){
    const col=rock[x];
    if(col.length<4||col[2]-col[1]<26||col[2]-col[1]>75)continue;
    const a=col[1],z=col[2];
    if(b.Miners.some(m=>Math.abs(m.X-x)<13&&Math.abs(m.Y-z)<16))continue;
    box(x,a,3,z-a,'#291c34');box(x,a,1,z-a,'#734148');
    for(let i=0;i<2;i++){
      const d=i*2-1;
      line(x+1,a+9,x+1+8*d,a,'#352136',2);
      line(x+1,a+7,x+1+8*d,a,'#70414b');
      line(x+1,z-6,x+1+5*d,z-1,'#291c34',2);
    }
    box(x-6,a,16,2,'#432338');box(x-6,a,16,1,'#925147');
    box(x+5,a+2,1,7,ink);box(x+3,a+8,5,6,ink);
    box(x+4,a+9,3,4,'#e56b3b');box(x+5,a+9,1,3,'#fffa94');
    glow(x+5,a+10,13,'#ff8b414d');
    x+=21;
  }
  for(const [x,y] of b.Cacti||[]){
    if(rock[x][0]!==y)continue;
    const seed=b.Seed^Math.imul(x,0x9e3779b1);
    pricklyPear(x,y,Math.min(y-4,16+(seed>>>16)%14),seed);
  }
  return image;
}

const letters={
 M:['1100011','1110111','1111111','1111111','1101011','1100011','1100011','1100011'],
 I:['1111','1111','0110','0110','0110','0110','1111','1111'],
 N:['110011','111011','111011','111111','111111','110111','110111','110011'],
 E:['111111','111111','110000','111110','111110','110000','111111','111111'],
 R:['111110','111111','110011','111111','111110','110110','110011','110011']
};
// Carve the wordmark from one mask. Each exposed edge gets a highlight,
// a bevel and a separate, offset copper extrusion.
function wordmark() {
  const image=layer(), r=rng(216), pixels=new Set();
  const scale=7;
  let left=round((W-45*scale)/2);
  for(const letter of 'MINIERE'){
    const rows=letters[letter];
    for(let i=0;i<8;i++)for(let j=0;j<rows[i].length;j++)if(rows[i][j]==='1'){
      for(let y=0;y<scale;y++)for(let x=0;x<scale;x++){
        pixels.add((i*scale+y)*W+left+j*scale+x);
      }
    }
    left+=(rows[0].length+1)*scale;
  }
  const top=25;
  for(const n of pixels){
    const x=n%W,y=floor(n/W)+top;
    if(!pixels.has(n-1)||!pixels.has(n+1)||!pixels.has(n-W)||!pixels.has(n+W)){
      box(x-3,y-3,7,18,'#1c102d');box(x-2,y-4,5,2,'#1c102d');
    }
  }
  for(const n of pixels){
    const x=n%W,y=floor(n/W)+top;
    box(x,y+3,1,8,'#7d2f29');box(x,y+2,1,6,!pixels.has(n-1)?'#ff9637':'#bd4821');
  }
  for(const n of pixels){
    const x=n%W,y=floor(n/W);
    let col=['#fff9b0','#ffed88','#ffdc5a','#ffca3d','#ffb438','#ff9d30','#f57b29','#ef6529'][floor(y/7)];
    if(y%7===6 && (x+y)%2===0)col=['#fff4a0','#ffe770','#ffd24b','#ffc23f','#ffae35','#fb902b','#f47027','#ed632b'][floor(y/7)];
    if(!pixels.has(n+1)||!pixels.has(n+W)) col='#a84324';
    else if(!pixels.has(n+2)||!pixels.has(n+W*2))col='#e75d20';
    if(!pixels.has(n-1)||!pixels.has(n-W))col='#ffffe1';
    else if(!pixels.has(n-2)||!pixels.has(n-W*2))col='#fff594';
    box(x,top+y,1,1,col);
    if(!r(215)&&pixels.has(n+3)&&pixels.has(n+W*2)){
      box(x,y+top,2,1,'#7b281d45');box(x,y+top+1,1,1,'#fff7b566');
    }
  }
  return image;
}

export function paintWeapon(canvas,i) {
  c=canvas.getContext('2d');c.imageSmoothingEnabled=false;
  const pal={'#':ink,a:'#fce9a8',w:'#fffbdf',y:'#ffcc38',o:'#ed842d',r:'#ed4846',b:'#a74435',t:'#61d5db',g:'#7285a9',s:'#bfcce0',v:'#45405f',l:'#a6e06a',d:'#45825c',p:'#b66bff',j:'#6a46ca',c:'#8dffff'};
  const rows=[
    ['             rrr','           rrrrb','         wssrrrb','        wssggrb ','    rr wssggvb  ','    rbwssggvv   ','    vwssggvv    ','    #sgggvv     ','  #g#vgvvvrr    ','  ya#vv  rrr    ',' yoa# #         ','oya             ','y               '],
    ['           oo    ','          bo     ','          yy     ','          wy     ','         awyo    ','        awyyo    ','       awyyoo    ','     awyyyoo     ','oaawyyyyyoo      ',' oyyyyyooo       ','  oooooo         '],
    ['            sssg','          ssggvg','        ssggvg  ','      ssggvgg   ','    bsggvgg     ','   oovggv       ','  obbo#v        ',' obbv#o         ','obbv  b         ','bbv             '],
    ['      gggg      ','    gtssstg     ','    vgggggv     ','    orrarro     ','    gssstgg     ','    vggggvv     ','   rsassgsgr    ','   rvggggvvr    ','   b ssssg b    ','     tvggv      ','      sgg       ','       g        '],
    ['       ss ggg   ','      sv gs s   ','     gggg gv    ','    dlldddgg    ','   dlldllldvg   ','  dllldllldv g  ','  dddddddddv  g ','  dlldlllddv    ','  dlldllldvv    ','  dddddddvv     ','   ddlddvv      ','    vvvvv       '],
    ['       ttttc    ','    cccwwc  c   ','   ct  jjppt t  ','  tc jpwwc pj   ','  c jpc vjc pj  ',' t tppj## c pj  ',' t jp c##jpp t  ','   jp cjvcpj c  ','  t jp cwwpj ct ','   t tppjj  tc  ','    c  cwwccc   ','     ctttt      '],
    ['           jcpp ','         jjwcpv ','        pccpvvg ','      sppjjsg   ','    ggccwggv    ','    gtsppvg     ','  gggwjjvv      ',' ggvvsggvg      ',' gvvg# pv       ','ggv    j        ','vv              '],
    ['           o   y','         yo  yo ','     o  oy yyo  ','      oyayayo   ','    yywaayyo  o ','   yawagvoyoyo  ','  oagggyvooo    ','  ygvbyyvoy     ','  ogbvgvby      ','  rvgvvvo       ','   rbroo        ','    rr          '],
    ['       oo       ','     ooywoo     ','    oy    yo    ','    oy  oo oy   ','     ooywoooy   ','       ss  oy   ','       vv  oy   ','  w    ss  oy   ','  ws   gg  oy   ',' wsss  gg  oy   ',' ss sg gg oy    ','  sg   ggoy     ','   sg ssgy      ','    sssg        ','     gg         '],
    ['    cccccccc    ','  cw        cc  ','  tc  w  c  ct  ','    tttttttt    ','    c  cc  c    ','  p c  cc  c p  ','    cwwwwwwc    ','     cwwwwc     ','    c cwwc c    ','    c  cc  c    ','  cc        cc  ',' cw   tttt   wc ','  tcccccccccct  ','   jjppppppjj   ','     jjjjjj     ']
  ][i];
  sprite(rows,pal,2,floor((16-rows.length)/2));
}
function lava(y,t) {
  box(0,y,W,H+16-y,'#c63037');
  box(0,y,W,3,'#ff9943');
  for(let x=0;x<W;x+=2){
    let h=round(sin(t*3+x*.13)+sin(x*.38-t*3));
    box(x,y+h-1,2,1,'#fff585');box(x,y+h,2,2,'#ffcb4b');
    box(x,y+3+h,2,3,'#f75126');
  }
  const r=rng(120);
  for(let i=0;i<270;i++){
    const v=y+3+r(31);
    box((r(W)+t*(r(10)+3))%W,v,3+r(12),1,['#ff8b38','#ffbd41','#ef5322','#922036'][r(4)]);
  }
  const g=c.createLinearGradient(0,y-18,0,y+3);
  g.addColorStop(0,'#ff561800');g.addColorStop(1,'#ff531849');box(0,y-18,W,22,g);
}
function embers(t,wind) {
  const r=rng(633);
  for(let i=0;i<82;i++){
    const v=(t*(3+r(12))+r(150))%150;
    const x=(r(W)+900+sin(t+i)*4+wind*v*.26)%W;
    if(v>120 && i%5)continue;
    box(x,239-v,1,1+r(2),['#ffdb7c','#ff9557','#ff6474','#ffeebb'][i%4]);
    if(i%11===0)glow(x,239-v,5,'#ff853676');
  }
}
// Fixed seeds keep the same shards in flight as an explosion ages.
function ring(x,y,r,color) {
  for(let i=0;i<r*7;i++){
    const a=2*PI*i/(r*7);
    box(x+cos(a)*r,y+sin(a)*r,1,1,color);
  }
}
// Buried blasting sticks with a brass band and a short, visible fuse.
function dynamite(x,y,t,age){
  if(age>=18)return;
  const lit=age>=0;
  glow(x,y,lit?15:9,lit?'#ff8b39cb':'#1a102dd1');
  c.save();c.translate(x,y);c.scale(.5,.5);
  for(let i=-1;i<=1;i++){
    const u=i*5-3,v=abs(i)*2;
    box(u,-9+v,7,17,ink);box(u+1,-8+v,5,15,'#9b1836');
    box(u+1,-8+v,4,13,lit?'#ffb83f':'#fc3642');
    box(u+2,-7+v,1,7,lit?'#fffbd7':'#ffc08f');
  }
  box(-8,-2,17,6,ink);box(-7,-1,15,3,'#ec9526');box(-7,-1,15,1,'#ffec93');
  box(-2,-2,5,5,ink);box(-1,-1,3,3,'#ffdb82');
  line(0,-9,4,-13,ink,2);line(4,-13,7,-13,ink,2);
  if(lit){
    const k=1-age/18;
    star(round(7*k),-9-round(4*k),3+age%3,'#fff37b');
    for(let i=0;i<5;i++)box((age*7+i*13)%21-10,-9-(age*2+i*11)%16,2,2,i%2?'#ff7328':'#fff6b8');
  }else if(sin(t*3+x)>.93)star(-5,-4,2,'#fff9b8');
  c.restore();
}
function impact(e,age,w,wind){
  if(age<0||age>54)return;
  const {X:x,Y:y,R:r,Effect:kind}=e,q=rng(1027+x*117+y+e.At*5);
  if(kind==='fuse')return;
  if(r===22)w=0; // A powder blast keeps its own colors, even after a vortex.
  if(kind==='pull'){
    if(age>=36)return;
    const d=age/36;
    glow(x,y,38,'#4167eab0');
    for(let i=0;i<30;i++){
      const a=i*2.4+d*4,r=4+((i*.31+1-d)%1)*47;
      const col=i%3?'#5ad7ff':'#e248fa';
      line(x+cos(a)*r,y+sin(a)*r,x+cos(a+.14)*(r-3),y+sin(a+.14)*(r-3),col);
    }
    ring(x,y,49*(1-d),'#ad8dfb');
    disk(x,y,7+2*sin(age*.6),'#53eefc');disk(x,y,5,ink);star(x,y,3,'#da9cff');
    return;
  }
  if(kind!=='blast'){
    const lava=kind==='splash',rail=w===6;
    if(age>(lava?35:13))return;
    if(age<5)star(x,y,5-age,rail?'#c483ff':'#fffca4');
    if(kind==='bounce')return;
    for(let i=0;i<(lava?20:5);i++){
      const speed=(lava?1.6:.8)+q(11)*.1,dx=(q(21)-10)*.13;
      const yy=y+age*(age*.084-speed);
      if(yy<=y)box(x+age*dx,yy,lava?2:1,2,rail?'#9dfbff':i%2?'#ff8b38':'#fff1a1');
    }
    return;
  }
  const cold=w===5,small=w===2,life=small?20:52;
  if(age>=life)return;
  const d=age/life,hot=cold?'#74ffff':w===1?'#fff46a':'#ffb335';
  if(age<16)glow(x,y,r*2.6,cold?'#7d86ffba':'#ff772dad');
  if(!small&&age<14)ring(x,y,r*(.5+age*.092),age<7?'#fffad9':cold?'#a16afa99':'#ffd89c88');
  // Scalloped fireball, a bright rim, then lifted layers of smoke.
  for(let i=0;i<(small?4:13);i++){
    const a=i*2.4,v=r*(.45+q(70)*.01);
    const reach=1-(1-d)**5;
    const xx=x+cos(a)*v*reach+wind*d*1.6;
    const yy=y+sin(a)*v*reach-(w===3?40:22)*d;
    const size=(1-d)*r*(.3+q(24)*.01);
    const shade=d<.25?(cold?'#6840bb':'#c3342f'):d<.48?'#743348':'#362642';
    const fill=d<.22?(cold?'#bf83ff':'#ff6029'):d<.42?'#ad4b42':d<.65?'#75415a':'#51405b';
    disk(xx,yy,size,shade);disk(xx,yy-size*.22,size*.82,fill);
    if(d<.28)disk(xx,yy-size*.2,size*.62,hot);
  }
  for(let i=0;i<(small?8:27);i++){
    const a=PI*(1.07+q(86)/100),speed=(.5+q(100)/80)*sqrt(r/9);
    const vx=cos(a)*speed,vy=sin(a)*speed-(w===3?.85:0);
    const xx=x+vx*age,yy=y+vy*age+.042*age*age;
    if(yy>y+r+6)continue;
    if(age<14)line(xx,yy,xx-vx*2,yy-vy*2,hot);
    box(xx,yy,i%3?1:2,2,age<14?'#fffed9':i%2?ink:hot);
  }
  if(d<.23){
    for(let i=0;i<11;i++){
      const a=i*PI*2/11,len=r*(1.1+q(80)*.01)*(1-d*4);
      line(x,y,x+len*cos(a),y+len*sin(a),hot,2);
    }
    disk(x,y,r*(1-d*4)*.98,'#fffee0');
  }
}

function projectile(f,w,frame,fuse,camera,scale){
  const path=f.Path,i=frame-f.At;
  if(i<0||!path.length||i>path.length+18)return;
  if(w===6){
    const [x,y]=path[0],[u,v]=path[Math.min(i,path.length-1)];
    const age=Math.max(0,i-path.length+1);
    if(age>10)return;
    c.save();c.globalAlpha=1-age/11;
    line(x-2,y-2,u-2,v-2,'#9b37ff80',5);
    line(x-1,y-1,u-1,v-1,'#da83ff',3);
    line(x,y,u,v,'#edffff');star(u,v,5,'#83ffff');
    c.restore();return;
  }
  for(let j=Math.max(0,i-15);j<Math.min(i,path.length);j++){
    const [x,y]=path[j],age=i-j;
    if(w===7){
      disk(x+sin(j*3),y,Math.max(1,6-age*.36),age<5?'#ffcc39':age<10?'#f0502f':'#9e454a');
    }else if(w===2){
      if(age<=4)line(x,y,...(path[j+1]||path[j]),'#ffdc7f');
    }else if(w===0){
      if(age<7)disk(x,y,age<4?2:1,age<3?'#fffbc1':'#ff8f2d');
      else if(j%3===0)disk(x,y-round(age*.18),2,'#e2cbce77');
    }else if(w!==3)box(x,y,2,2,w===5?'#82d2fb':age>8?'#dac3ce77':'#fff6cfbb');
  }
  if(i>=path.length)return;
  const [x,y]=path[i];
  // Keep the bearing of a high lob readable even above the mine roof.
  if(y<camera.top-5/camera.zoom){
    c.save();c.translate(x,camera.top+4/camera.zoom);c.scale(scale,scale);
    for(let j=0;j<5;j++)box(-j,j,2*j+1,1,ink);
    for(let j=0;j<3;j++)box(-j,j+1,2*j+1,1,'#ffda67');
    c.restore();return;
  }
  if(w!==2)glow(x,y,w===7?16:9,w===5?'#7969ffbf':'#ffbb4b86');
  switch(w){
    case 0:{
      const [u,v]=path[Math.max(0,i-1)],a=Math.atan2(y-v,x-u);
      c.save();c.translate(x,y);c.rotate(a);
      box(-4,-2,7,5,ink);box(-3,-1,5,3,'#8fa2ba');box(2,-1,2,3,'#f14332');box(-3,-1,5,1,'#fffada');
      c.restore();break;
    }
    case 1:
      if(f.At){disk(x,y,2,'#b65525');disk(x,y-1,1,'#ffea57');break;}
      c.save();c.translate(x,y);c.rotate(i*.23);
      box(-4,0,8,2,ink);box(-3,-1,6,2,'#ffde47');box(2,-3,2,3,'#ffde47');box(-4,-2,2,2,'#ffe359');c.restore();break;
    case 2:box(x,y,2,1,'#fffaf1');break;
    case 3:
      box(x-3,y-9,7,11,ink);box(x-2,y-8,5,6,'#ed5c35');
      for(let j=0;j<3;j++)box(x-2+(i+j)%2,y-3+j,4-j,1,'#fff6cd');
      break;
    case 4:
      disk(x,y,4,ink);disk(x,y,3,'#5ea253');box(x-2,y-2,2,1,'#d7f78b');
      box(x-1,y-5,3,2,'#9baabb');
      if(i%(i>fuse*60-30?6:15)<3)star(x+1,y-5,2,'#ff5136');
      c.save();c.translate(x,y-7);c.scale(scale*.57,scale*.57);
      box(-6,-12,12,12,ink);c.font='10px Miniera,monospace';c.textAlign='center';
      c.fillStyle=i>=fuse*60-60?'#ff8366':'#fff5b9';c.fillText(String(Math.max(1,fuse-floor(i/60))),0,-2);
      c.restore();
      break;
    case 5:disk(x,y,4,'#a959eb');disk(x,y,3,ink);star(x,y,2,'#89fdff');break;
    case 7:disk(x,y,6,'#ffe244');disk(x,y,5,'#72273b');disk(x-1,y-1,3,'#b65037');box(x,y,2,2,'#ff9b37');break;
  }
}

// Coordinates passed to the camera use the unzoomed 480 x 240 viewport.
// The inverse transform is shared by pointer aiming and cursor-anchored zoom.
// Extra travel in screen units. A corner of the mine can be pulled
// roughly a third of the way across the screen at any magnification.
const panX=152, panY=72, borderY=panY+18;
export class Camera {
  zoom=1; left=0; top=0;
  moving=false;
  lead={};
  get fitted(){return this.zoom===1&&this.left===0&&this.top===0;}
  get outside(){
    return this.left<0||this.top<0||this.left>W-W/this.zoom||this.top>H-H/this.zoom;
  }
  point(x,y){return [this.left+x/this.zoom,this.top+y/this.zoom];}
  place(x,y,extra=false){
    const minX=extra?-panX/this.zoom:0,minY=extra?-panY/this.zoom:0;
    this.left=Math.max(minX,Math.min(W-W/this.zoom-minX,x));
    this.top=Math.max(minY,Math.min(H-H/this.zoom-minY,y));
  }
  center(x,y){this.place(x-W/2/this.zoom,y-H/2/this.zoom);}
  stop(){
    this.moving=false;
    this.lead={};
  }
  pan(dx,dy,extra=false){
    this.stop();
    this.place(this.left-dx/this.zoom,this.top-dy/this.zoom,extra);
  }
  scale(z,x=W/2,y=H/2,extra=false,anchor=this.point(x,y)){
    this.stop();
    const [u,v]=anchor;
    this.zoom=Math.max(1,Math.min(4,z));
    this.place(u-x/this.zoom,v-y/this.zoom,extra);
  }
  // Smooth the viewport edges together, so even a move between opposite
  // corners stays inside the mine. Two exponential stages ease both ends
  // of a turn change without overshoot. Times are in milliseconds.
  glide(x,y,z,ms,tau=56){
    const w=W/z,h=H/z;
    const left=Math.max(0,Math.min(W-w,x-w/2));
    const top=Math.max(0,Math.min(H-h,y-h/2));
    if(!this.moving&&this.zoom===z&&this.left===left&&this.top===top)return;
    const t=ms/tau,k=Math.exp(-t);
    const step=(key,value,target)=>{
      const gap=(this.lead[key]??value)-target;
      this.lead[key]=target+gap*k;
      return target+(value-target+gap*t)*k;
    };
    const width=step('width',W/this.zoom,w);
    const u=step('left',this.left,left),v=step('top',this.top,top);
    this.moving=abs(width-w)+abs(u-left)+abs(v-top)>.12;
    if(this.moving){
      const outside=this.outside;
      this.zoom=W/width;
      // The starting view may have been dragged beyond the rock.
      // Ease back from there without snapping to the edge first.
      this.place(u,v,outside);
    }else{
      this.zoom=z;this.left=left;this.top=top;
      this.stop();
    }
  }
  // Give the barrel room. Anchor the choice of rival to the turn's starting
  // point so a single step never flips the view to the other side of a cliff.
  aim(board,x,y,dir,ms,focus=false){
    if(focus)return this.glide(x,y-12,2.15,ms,72);
    const origin=board.Miners[board.Active];
    let target, best=Infinity;
    for(const [i,m] of board.Miners.entries()){
      if(!m.HP||(i>>2)===(board.Active>>2)||(m.X-origin.X)*dir<0)continue;
      const score=abs(m.X-origin.X)+.55*abs(m.Y-origin.Y);
      if(score<best){best=score;target=m;}
    }
    const dx=target?abs(target.X-x):115;
    const dy=target?target.Y-y:0;
    const z=Math.max(1,Math.min(1.72,W/(dx+104),H/(abs(dy)+94)));
    this.glide(x+dir*dx/2,y+dy/2-14,z,ms,85);
  }
  // Frame a stretch of the replay instead of chasing each bounce. Near
  // shots hold both ends of the arc, long shots move across the mine.
  action(shot,frame,after,ms){
    let l=Infinity,r=-Infinity,t=Infinity,b=-Infinity;
    function include(x,y){
      l=Math.min(l,x);r=Math.max(r,x);
      t=Math.min(t,Math.max(0,y));b=Math.max(b,Math.max(0,y));
    }
    // Let the blast play for 200 ms before moving to the damage tally.
    const damage=frame>=shot.Frames+12&&shot.Tally?.length;
    if(damage){
      // One steady composition for the entire sequence of health counts.
      for(const d of shot.Tally){
        const m=after.Miners[d.Miner];
        include(m.X,(m.HP?m.Y:graveY(after,m))-14);
      }
    }else{
      const at=Math.min(floor(frame),shot.Frames-1);
      // Compose timed explosives once. Chasing a bouncing grenade or
      // switching between two fuses makes a still ledge appear to move.
      const timed=shot.Fuse||shot.Impacts?.some(e=>e.Effect==='fuse');
      const start=timed?0:Math.max(0,at-28),end=timed?shot.Frames+18:at+36;
      for(const f of shot.Flights){
        const last=Math.min(f.Path.length-1,end-f.At);
        for(let i=Math.max(0,start-f.At);i<=last;i++)include(...f.Path[i]);
      }
      for(const e of shot.Impacts||[]){
        if(e.At<start||e.At>end||!e.R)continue;
        include(e.X-e.R,e.Y-e.R);include(e.X+e.R,e.Y+e.R);
      }
      for(const track of shot.Tracks){
        if(!track)continue;
        for(const [tick,x,y] of track){
          if(tick>end)break;
          if(tick>=start)include(x,y-10);
        }
      }
    }
    if(l>r)return;
    const z=Math.max(1,Math.min(damage?1.55:1.35,W/(r-l+96),H/(b-t+88)));
    this.glide((l+r)/2,(t+b)/2,z,ms,damage?88:65);
  }
}

// Snap the thumb and its input to the same axis. Around a diagonal,
// favour the previous direction so small tremors don't swap walk and aim.
export function stickOffset(dx,dy,grip){
  const bias=grip.x ? .85 : grip.y ? 1/.85 : 1;
  return abs(dx)>=abs(dy)*bias ? [dx,0] : [0,dy];
}

export function shotPower(ms){
  return Math.min(100,10+floor(Math.max(0,ms)*90/1400));
}

export const teleport=9;
// Pick the first floor below the pointer, allowing a tap on its top edge.
// Never look through a blocked floor to a deeper one. The server independently
// checks the exact landing against the live terrain and crew positions.
export function landingAt(b,x,y,rising,from=b.Miners[b.Active].X){
  if(x<6||x>=W-6||y< -15||y>=b.Lava)return 0;
  const col=b.Rock[x]||[];
  for(let i=0;i<col.length;i+=2){
    if(col[i+1]<=y)continue;
    const feet=col[i];
    if(feet<9||feet<y-3||feet>=b.Lava-(rising?5:0))return 0;
    for(let k=x-2;k<=x+2;k++){
      const rock=b.Rock[k]||[];
      for(let j=0;j<rock.length;j+=2){
        if(rock[j+1]>feet-8&&rock[j]<feet-(k===x?0:2))return 0;
      }
    }
    if(x===from&&b.Walk[x-b.Left]===feet)return 0;
    if(b.Miners.some((m,k)=>m.HP&&(k===b.Active?m.X===x&&m.Y===feet:abs(m.X-x)<7&&abs(m.Y-feet)<8)))return 0;
    return feet;
  }
  return 0;
}

// Two rims of a transport pad. The scan lifts off at the source and
// descends at the destination, with a quiet pulse while choosing a spot.
function portal(x,y,t,progress){
  const preview=progress==null;
  const height=preview?11+round(1.5*sin(t*5)):round(2+16*progress);
  glow(x,y-5,15,preview?'#3effff66':'#74ffffc0');
  for(const z of [y,y-height]){
    box(x-6,z-1,13,3,ink);
    box(x-4,z-2,9,5,ink);
    for(const dir of [-1,1]){
      box(x-4,z+dir,9,1,dir===1?'#52e0fa':'#dfffff');
      box(x+(dir===1?4:-5),z,2,1,'#93fffb');
    }
  }
  if(!preview)box(x-3,y-height,7,height,'#60fff883');
  for(let i=0;i<7;i++){
    const u=x+(i%2?1:-1)*(3+i%5);
    const v=y-1-((i*5+t*13)%height);
    box(u,v,1,preview?1:3,i%2?'#99ffff':'#ffffff');
  }
  if(preview){
    for(let i=0;i<4;i++)box(x-3+i,y-height-7+i,7-2*i,1,'#acffff');
  }
}
export function health(from,to,d,frame){
  if(frame<=d.At)return from;
  if(frame>=d.Stop)return to;
  return from-floor((from-to)*(frame-d.At)/(d.Stop-d.At));
}

// The sight indicates the barrel direction only. No simulated trajectory.
function reticle(x,y,a,scale){
  const u=round(x+cos(a*PI/180)*20),v=round(y-4-sin(a*PI/180)*20);
  c.save();c.translate(u,v);c.scale(.5*scale,.5*scale);
  for(let i=0;i<4;i++){
    box(-1,-9,3,7,ink);box(0,-8,1,5,'#fffada');
    c.rotate(PI/2);
  }
  box(-1,-1,3,3,ink);box(0,0,1,1,'#ffde52');
  c.restore();
}

function lifeline(anchor,x,y,aiming){
  if(!anchor)return;
  const [u,v]=anchor;
  if(!aiming){
    c.save();c.scale(.5,.5);
    line(2*u-1,2*v-1,2*x-1,2*y-9,ink,3);
    line(2*u,2*v,2*x,2*y-8,'#ffcb71');
    const n=Math.hypot(u-x,v-y+4);
    for(let i=3;i<n;i+=3)box(2*u+2*i*(x-u)/n,2*v+2*i*(y-v-4)/n,1,1,'#fffada');
    c.restore();
  }
  disk(u,v,3,ink);disk(u,v,2,aiming?'#72faff':'#ffce60');
  box(u-1,v-1,2,2,ink);box(u-1,v-2,2,1,'white');
}

// Gravestones are scenery, never obstacles. If another blast takes the
// floor away the stone rests on the next ledge or sinks into the lava.
export function graveY(b,m){
  const col=b.Rock[m.X]||[];
  for(let j=0;j<col.length;j+=2){
    if(col[j+1]>m.Y)return Math.min(b.Lava,Math.max(m.Y,col[j]));
  }
  return b.Lava;
}
function headstone(x,y,age,team){
  if(age<32){
    const k=age/32;
    if(age<13){
      const size=round(8*sin(PI*age/13));
      glow(x,y-4,17,'#ff912a88');
      disk(x,y-4,size,'#ed5a37');
      disk(x,y-4,size*.76,'#ffce4d');
      star(x,y-4,Math.max(1,size-2),'#ffffc8');
    }
    for(let i=0;i<13;i++){
      const a=i*2.4,r=(9+i%5*2)*k;
      const u=x+cos(a)*r,v=y-4+sin(a)*r-36*k*(1-k);
      if(v<y)box(u,v,age<14?2:1,1,i%3?'#ffc455':colors[team][0]);
    }
    if(age<10){
      box(x-3,y-20,7,9,ink);
      c.save();c.translate(x,y-13);c.scale(.7,.7);
      c.font='10px Miniera,monospace';c.textAlign='center';
      c.fillStyle='#ff9975';c.fillText('0',0,0);c.restore();
      return;
    }
    const t=Math.min(1,(age-10)/17);
    y+=round(9*(1-t)-5*sin(t*PI));
  }
  c.save();c.translate(x,y);c.scale(.5,.5);
  box(-9,-16,19,16,ink);box(-7,-19,15,4,ink);box(-4,-20,9,1,ink);
  box(-7,-15,15,13,'#767495');box(-6,-17,13,3,'#b3b0c9');
  box(-4,-18,9,2,'#efe5db');box(-7,-15,13,11,'#b3b0c9');
  box(-7,-15,1,11,'#efe5db');
  sprite(['##..###.##.','#.#..#..#.#','##...#..##.','#.#..#..#..','#.#.###.#..'],{'#':ink},-5,-13);
  box(-10,-4,21,4,ink);box(-9,-3,19,2,'#736c8a');box(-8,-3,12,1,'#aba8be');
  box(6,-6,1,4,'#67ac65');box(5,-6,3,2,colors[team][0]);
  c.restore();
}

export function renderer(canvas) {
  const view=canvas.getContext('2d',{alpha:false});
  // Keep the 480-unit mine and camera coordinates intact. Wider screens
  // see more terrain to either side of the camera at the same pixel scale.
  let labelScale=1,width=W,supports;
  function resize(w,h){
    const wide=document.body.matches('.playing.pilot')&&w/h>W/(H+30)+.001;
    width=wide?(H+30)*w/h:W;
    const density=wide?Math.min(3,1920/width):4;
    if(canvas.width!==round(width*density))canvas.width=round(width*density);
    if(canvas.height!==round((H+30)*density))canvas.height=round((H+30)*density);
    view.imageSmoothingEnabled=false;
    view.setTransform(canvas.width/width,0,0,canvas.height/(H+30),0,0);
    view.translate((width-W)/2,15);
    supports=null;
  }
  resize(W,H+30);
  new ResizeObserver(([entry])=>{
    const {width:w,height:h}=entry.contentRect;
    if(!w||!h)return;
    resize(w,h);
    labelScale=Math.min(2.2,Math.max(1,1050*width/(w*W)));
  }).observe(canvas);
  const horizon=sky(),logo=wordmark();
  const ridge=Array.from({length:W},(_,x)=>{
    const u=Math.min(x,W-1-x);
    if(u<44)return 144+round(sin(u*.13)*5);
    if(u<104)return 150;
    return round(151+(u-104)*.7+Math.max(0,u-126)*1.5+sin(u*.29)*3);
  });
  const titleLand=titleRidge(ridge.map(y=>[Math.min(H,y),H]),802);
  let terrain, previous,original;
  let carved=0;
  function ground(b,events,frame,initial) {
    if(previous!==b){
      if(previous?.Seed!==b.Seed)original=initial||b.Rock;
      terrain=quarry(b,original);previous=b;carved=0;
    }
    if(events&&carved<events.length&&events[carved].At<=frame){
      c=terrain.getContext('2d');
      c.globalCompositeOperation='destination-out';
      while(carved<events.length&&events[carved].At<=frame){
        const e=events[carved++];
        if(e.R)disk(e.X,e.Y,e.R,ink);
      }
      c.globalCompositeOperation='source-over';
    }
    c=view;c.drawImage(terrain,0,0,W,H);
  }
  function backdrop(t,battle=false) {
    c=view;
    box(0,-15,W,15,'#19183d');
    for(let j=0;j<28;j++)box((j*97)%W,-(j*13%15)-1,1,1,j%5?'#5c5786':'#ead9ef');
    c.drawImage(horizon,0,0);
    if(battle){
      box(0,-15,W,H+15,'#1514306b');
      const mist=c.createLinearGradient(0,70,0,200);
      mist.addColorStop(0,'#1a1c4500');mist.addColorStop(1,'#121329cc');
      box(0,70,W,H-70,mist);
    }else cables(t);
    for(let i=0;i<5;i++){
      const x=(t*7+123+i*6)%510,y=96+sin(t*.72+i)*3.3+i;
      const flap=Math.sign(sin(t*7+i));
      box(x,y,1,1,'#56305b');box(x-2,y+flap,2,1,'#56305b');box(x+1,y+flap,2,1,'#56305b');
    }
  }
  // Beyond either end of the traversable rock, continue the distant
  // skyline behind the mine supports. Never mirror playable terrain.
  function outskirts(extra){
    const image=layer(W+extra*2,H+borderY*2),r=rng(314);
    c.translate(extra,borderY);
    box(-extra,-borderY,image.width,image.height,ink);
    box(-extra,-borderY,image.width,borderY,'#171637');
    for(let i=0;i<120;i++)box(r(image.width)-extra,-r(borderY)-1,1,1,i%7?'#564a78':'#c3b9dd');
    // Let the lava cool into darker bands below its usual visible edge.
    const bands=['#c63037','#b3293c','#93233e','#721f40','#501b3c','#341735','#21142f'];
    bands.forEach((color,i)=>{
      const y=H+15+i*11;
      box(0,y,W,11,color);
      for(let j=0;j<52;j++)box(r(W-12),y-r(4),3+r(10),4,color);
    });
    for(const edge of [0,W]){
      c.save();
      c.translate(edge,0);
      if(!edge)c.scale(-1,1);
      const slice=Math.min(extra,112);
      c.drawImage(horizon,edge?W-slice:0,0,slice,H,0,0,extra,H);
      box(0,0,extra,H,'#15143094');
      const heat=c.createLinearGradient(0,H-30,0,H+borderY);
      heat.addColorStop(0,'#68203900');heat.addColorStop(.4,'#602037');heat.addColorStop(1,ink);
      box(0,H-30,extra,borderY+30,heat);
      for(let x=0;x<extra;x+=46){
        box(x,0,6,H+borderY,'#17122b');box(x+1,0,1,H+borderY,'#3e2d4d');
        for(let y=0;y<H+borderY;y+=48){
          line(x,y,x+46,y+48,'#17122b',3);
          box(x-1,y,8,5,'#473053');box(x+2,y+2,2,1,'#b67b81');
        }
      }
      c.restore();
    }
    return image;
  }
  function menu(t) {
    backdrop(t);
    c.drawImage(titleLand,0,0);
    miner(69,150,0,t,1,2,25,0,true);
    miner(411,150,1,t,-1,2,155,0,true);
    lava(224,t);embers(t,1.3);
    c.drawImage(logo,0,0);
    for(let i=0;i<5;i++){
      const phase=(t*.31+i*.21)%1;
      if(phase<.11){
        const x=[90,197,269,363,143][i], y=[26,51,28,66,79][i];
        star(x,y,round(4*sin(phase/.11*PI)),'#ffffe9');glow(x,y,8,'#fffebe99');
      }
    }
  }
  function play(t,state,move,anim,camera,interactive,power) {
    const s=anim?.shot,frame=anim?.frame||0;
    const b=anim?.before||state.Board,after=state.Board;
    const impacts=s?.Impacts||[],settled=s&&!s.Jump&&frame>=s.Frames;
    const scale=Math.max(1,labelScale/camera.zoom);
    view.save();
    view.scale(camera.zoom,camera.zoom);
    view.translate(-camera.left,-camera.top);
    if(t&&impacts.length){
      let kick=0;
      for(const e of impacts){
        const age=frame-e.At;
        if(age>=0&&age<11&&e.Effect==='blast')kick=Math.max(kick,e.R*.14*(1-age/11));
      }
      if(kick){
        box((W-width)/2,-15,width,H+30,ink);
        view.translate(round(kick*cos(frame*3)),round(kick*sin(frame*2)));
      }
    }
    if(width>W||camera.outside){
      const extra=Math.ceil((width-W)/2)+panX+2;
      supports??=outskirts(extra);
      view.drawImage(supports,-extra,-borderY);
    }
    backdrop(t,true);
    ground(settled?after:b,settled?null:impacts,frame,state.Original);
    for(const [x,y] of b.Charges||[]){
      if(!x||y>=b.Lava)continue;
      const fuse=impacts.find(e=>e.Effect==='fuse'&&e.X===x&&e.Y===y);
      dynamite(x,y,t,fuse?frame-fuse.At:-1);
    }
    const rise=settled?Math.min(1,(frame-s.Frames)/31):0;
    lava(round(b.Lava+(after.Lava-b.Lava)*rise),t);embers(t,b.Wind);
    const {ride,exit}=move;
    const liningUp=s&&frame<0&&frame>=-anim.hold;
    const aiming=!anim&&!ride&&!exit&&interactive&&move.weapon!==3&&move.weapon!==7&&move.weapon!==teleport;
    if(exit?.own){
      const {Left,Walk}=state.Retreat;
      for(let j=0;j<Walk.length;j+=2)box(Left+j,Walk[j]+2,1,1,'#ffed93');
    }
    if(!anim&&interactive&&!ride&&!exit){
      for(let x=b.Left;x<=b.Right;x+=3)box(x,b.Walk[x-b.Left]+2,2,1,'#ffe9ae');
      if(move.peek){
        const [x,y]=state.Landings?.[move.x-b.Left][move.peek<0?0:1]||[];
        if(x){
          const h=y-8+round(1.5*sin(t*6));
          box(x-5,y-1,11,2,ink);box(x-4,y-1,9,1,'#ffdc62');
          for(let j=0;j<4;j++)box(x-3+j,h+j,7-j*2,1,'#ffdc62');
        }
      }
    }
    const drop=liningUp?s.Weapon:!anim&&interactive&&!ride&&!exit?move.weapon:-1;
    const target=liningUp?s.Target:move.target;
    if((drop===3||drop===7)&&target>=0){
      const height=Math.min(b.Rock[target]?.[0]??b.Lava,b.Lava);
      const slope=drop===7 ? .4*((liningUp?s.Approach:move.approach)||0) : 0;
      for(const offset of drop===3?[0]:[-29,0,29]){
        // Mark the approach in calm air. Leave wind correction to the player.
        for(let y=0;y<height;y+=5){
          const x=round(target+offset+slope*(y-height));
          if(x<0||x>=W)continue;
          if(y>=(b.Rock[x]?.[0]??b.Lava))break;
          line(x,y,x+2*slope,y+2,liningUp?'#ff8b67':'#fff1c8');
        }
      }
      box(target-6,height-1,13,2,'#fff6b8');
    }
    const anchor=anim?.anchor||(ride?.attached?ride.hook.anchor:null);
    if((aiming||!anim&&interactive&&ride?.canCast)&&move.weapon===8)lifeline(move.hook?.anchor,0,0,true);
    if(anchor)lifeline(anchor,ride?.x??anim.position[0],ride?.y??anim.position[1],false);
    // Paint memorials first so they never obscure a live miner.
    for(const [i,m] of b.Miners.entries()){
      if(anim?anim.hp[i]:m.HP)continue;
      const end=after.Miners[i];
      const floorY=graveY(after,end);
      if(m.HP){
        const age=frame-anim.fallen[i];
        const sink=floorY>=after.Lava?Math.max(0,age-25):0;
        if(sink<12)headstone(end.X,floorY+sink,age,i>>2);
      }else{
        const y=graveY(b,m);
        if(y<b.Lava)headstone(m.X,round(y+(floorY-y)*rise),Infinity,i>>2);
      }
    }
    for(const [i,m] of b.Miners.entries()){
      const hp=anim?anim.hp[i]:m.HP;
      if(!hp)continue;
      const active=i===(exit?.i??b.Active),aim=active&&(s||interactive)&&!ride&&!exit;
      const position=active&&anim?.position;
      let x=position?position[0]:aim?(s?s.X:move.x):m.X;
      let y=position?position[1]:aim?b.Walk[x-b.Left]:m.Y;
      if(active&&(ride||exit)){x=(ride||exit).x;y=(ride||exit).y;}
      for(const [at,u,v] of s?.Tracks?.[i]||[]){
        if(at>frame)break;
        x=u;y=v;
      }
      const end=after.Miners[i];
      if(settled&&!end.HP)y=round(y+(graveY(after,end)-y)*rise);
      let angle=aim?(s?s.Angle:move.angle):(m.X>W/2?160:20);
      if(active&&s&&frame<0){
        if(s.Jump)angle=s.Jump<0?160:20;
        else if(anim.hold){
          const start=angle>90?165:15;
          angle=start+(angle-start)*Math.max(0,1+frame/anim.hold);
        }
      }
      const weapon=ride||exit||anchor?8:aim?(s?s.Weapon:move.weapon):0;
      if(active&&exit)angle=move.dir<0?160:20;
      if(active&&ride)angle=move.angle;
      const step=anim?anim.step:ride?-1:move.striding||exit?.path?move.walk:0;
      const zoom=Math.min(scale,(y*2-19)/23);
      const sight=active&&(aiming||liningUp&&drop!==3&&drop!==7&&drop!==teleport);
      if(active&&s?.Weapon===teleport&&frame>=0&&frame<s.Frames){
        const progress=1-abs(1-2*frame/s.Frames);
        c.save();c.globalAlpha=1-progress;
        miner(x,y,i>>2,t,angle>90?-1:1,.32,angle,0,false);
        c.restore();
        portal(x,y,t,progress);
        continue;
      }
      crewMember(i,x,y,hp,t,angle,weapon,active&&(!s||frame<0)&&!b.Reason,active?step:0,zoom,sight,liningUp?anim.power:power,active&&anchor,active&&ride?ride.dir??move.dir:undefined);
      if(sight&&liningUp)reticle(x,y,angle,scale);
      if(active&&exit?.own){
        const left=Math.max(0,Math.ceil((exit.end-performance.now())/250));
        c.save();c.translate(x,y-10-13*zoom);c.scale(scale*.5,scale*.5);
        box(-13,-3,26,6,ink);
        for(let j=0;j<left;j++)box(-12+j*2,-2,1,4,left>4?'#8bffca':'#ff815e');
        c.restore();
      }
      if(anim?.counting===i){
        c.save();c.translate(x,Math.max(7,y-11-14*zoom));c.scale(zoom*.75,zoom*.75);
        c.font='10px Miniera,monospace';c.textAlign='center';
        const text='-'+(m.HP-end.HP);
        box(-15,-9,30,12,ink);c.fillStyle='#ff9975';c.fillText(text,0,0);
        c.restore();
      }
    }
    if(drop===teleport){
      if(target>=0)portal(target,liningUp?s.TargetY:move.targetY,t);
      else if(move.miss){
        const {x,y}=move.miss;
        disk(x,y,6,ink);
        for(const d of [-1,1])line(x-3,y-3*d,x+3,y+3*d,'#ff746f',2);
      }
    }
    if(aiming)reticle(move.x,b.Walk[move.x-b.Left],move.angle,scale);
    if(s&&!s.Jump&&frame>=0){
      for(const f of s.Flights)projectile(f,s.Weapon,frame,s.Fuse||2,camera,scale);
      for(const e of impacts)impact(e,frame-e.At,s.Weapon,b.Wind);
    }
    view.restore();
  }
  return {menu,play,get width(){return width;}};
}
