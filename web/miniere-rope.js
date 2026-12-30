// Client prediction for internal/miniere/rope.go. The server receives the
// input sequence, never the predicted coordinates. One digit per 60 Hz tick.
const solid=(col,y)=>{
  if(!col)return false;
  for(let i=0;i<col.length;i+=2)if(col[i]<=y&&y<col[i+1])return true;
  return false;
};
export function hook(b,x,y,angle){
  const radians=angle*Math.PI/180;
  const dx=Math.round(1024*Math.cos(radians)),dy=-Math.round(1024*Math.sin(radians));
  if(dy>=0)return;
  const n=Math.max(Math.abs(dx),-dy);
  for(let t=1;t<=220;t++){
    const u=x+Math.round(t*dx/n),v=y-4+Math.round(t*dy/n);
    if(u<0||u>=b.Rock.length||v<0)return;
    if(solid(b.Rock[u],v)){
      if(y-4-v<5||t<8)return;
      return {dx,dy,anchor:[u,v]};
    }
  }
}

const quantize=x=>Math.round(x*1000)/1000;
export class Swing {
  keys=''; tick=0; attached=true; casts=[];
  constructor(board,x,y,hook,angle=Math.round(Math.atan2(-hook.dy,hook.dx)*180/Math.PI),dir=angle>90?-1:1){
    this.board=board;
    this.initialHook=hook;
    this.elevation=Math.min(angle,180-angle);
    this.dir=dir;
    this.x=this.fx=x;this.y=this.fy=y;
    this.vx=0;this.vy=-1.6;
    this.attach(hook);
  }
  attach(hook){
    this.hook=hook;this.attached=true;
    const ax=this.fx-hook.anchor[0],ay=this.fy-4-hook.anchor[1];
    this.length=Math.max(7,Math.sqrt(ax*ax+ay*ay)-2);
  }
  // Facing follows horizontal motion; preserve the elevation chosen
  // on the ground, even through free fall and subsequent casts.
  get angle(){return this.dir<0?180-this.elevation:this.elevation;}
  get canCast(){return !this.sent&&this.tick<360&&this.casts.length<16;}
  get canRehook(){return !this.attached&&this.canCast;}
  toggle(angle=this.angle){
    if(this.sent||this.tick>=360||!this.tick)return false;
    if(this.attached){
      if(this.keys.length!==this.tick)return false;
      this.attached=false;
      return true;
    }
    if(!this.canRehook||this.keys.length===this.tick)return false;
    const h=hook(this.board,this.x,this.y,angle);
    if(!h)return false;
    this.attach(h);
    this.casts.push([h.dx,h.dy]);
    return true;
  }
  minerAt(x,y){
    const b=this.board;
    for(let i=0;i<b.Miners.length;i++){
      const m=b.Miners[i];
      if(i!==b.Active&&m.HP&&Math.abs(x-m.X)<7&&Math.abs(y-m.Y)<8)return m;
    }
  }
  free(x,y){
    const b=this.board;
    if(x<5||x>=b.Rock.length-5||y<11||this.minerAt(x,y))return false;
    for(let i=1;i<=8;i++)if(solid(b.Rock[x],y-i))return false;
    return true;
  }
  step(horizontal,vertical){
    let u=this.vx*.994,v=this.vy+.105;
    this.tick++;
    if(this.attached){
      // Pad only intermediate falls, leaving the final fall implicit.
      this.keys=this.keys.padEnd(this.tick-1,'9')+(4+horizontal+3*vertical);
      this.length=Math.max(7,Math.min(220,this.length+.72*vertical));
      u+=.087*horizontal;
      const dx=this.fx+u-this.hook.anchor[0],dy=this.fy+v-4-this.hook.anchor[1];
      const d=Math.sqrt(dx*dx+dy*dy);
      if(d>this.length){
        u-=dx*(1-this.length/d);
        v-=dy*(1-this.length/d);
      }
    }
    u=Math.max(-3.8,Math.min(3.8,u));v=Math.max(-4.2,Math.min(4.2,v));
    for(let j=0;j<5;j++){
      const nx=this.fx+u/5,ny=this.fy+v/5,a=Math.round(nx),c=Math.round(ny);
      if(this.free(a,this.y)){this.fx=nx;this.x=a;}else u=0;
      if(this.free(this.x,c)){this.fy=ny;this.y=c;}else v=0;
      if(this.y>=this.board.Lava||(!this.attached&&v>=0&&solid(this.board.Rock[this.x],this.y)))return true;
    }
    if(!this.attached&&v===0){
      const m=this.minerAt(this.x,this.y+1);
      if(m){
        const x=this.x+(this.x<m.X?-1:1);
        if(this.free(x,this.y))this.fx=this.x=x;
      }
    }
    this.fx=quantize(this.fx);this.fy=quantize(this.fy);
    this.vx=quantize(u);this.vy=quantize(v);
    this.dir=Math.sign(this.vx)||this.dir;
    if(this.tick>=360)this.attached=false;
    return this.tick>=this.keys.length+150;
  }
}
