"use strict";
/* The part of KIS that reads and draws .swf art. Reading only: nothing here
   can write a file. Copied from KIS's core.js, so fix bugs there first. */
const canvas=(w,h)=>Object.assign(document.createElement("canvas"),{width:w,height:h});
const SHAPE_CODES={2:1,22:2,32:3,83:4};
const BITMAP_CODES=new Set([6,20,21,35,36,90]);
const DEFINE_CODES=new Set([2,6,7,10,11,13,14,20,21,22,32,33,34,35,36,37,39,46,48,60,75,83,84,87,90,91]);
const u16=(b,p)=>b[p]|b[p+1]<<8, u32=(b,p)=>(b[p]|b[p+1]<<8|b[p+2]<<16|b[p+3]<<24)>>>0;
async function streamThrough(u8,ts){ return new Uint8Array(await new Response(new Blob([u8]).stream().pipeThrough(ts)).arrayBuffer()); }
const inflate=u8=>streamThrough(u8,new DecompressionStream("deflate"));
const tintCache=new WeakMap();
const MAXPX=1400;
function readTags(b,pos,end){
  const out=[];
  while(pos+2<=end){
    const h=u16(b,pos), code=h>>6; let ln=h&63, hp=pos+2;
    if(ln===63){ ln=u32(b,hp); hp+=4; }
    out.push({code,start:pos,hp,ln,end:hp+ln});
    pos=hp+ln; if(code===0) break;
  }
  return out;
}
/* ---- bit reader ---- */
class BR{
  constructor(b,p){ this.b=b; this.p=p; this.bit=0; }
  align(){ if(this.bit){ this.p++; this.bit=0; } }
  ub(n){ let v=0; for(let i=0;i<n;i++){ v=v*2+((this.b[this.p]>>(7-this.bit))&1); if(++this.bit===8){ this.bit=0; this.p++; } } return v; }
  sb(n){ if(!n) return 0; const v=this.ub(n); return v>=2**(n-1)? v-2**n : v; }
  u8(){ this.align(); return this.b[this.p++]; }
  u16(){ this.align(); const v=u16(this.b,this.p); this.p+=2; return v; }
  i16(){ const v=this.u16(); return v>=32768?v-65536:v; }
  rect(){ this.align(); const n=this.ub(5); const r=[this.sb(n),this.sb(n),this.sb(n),this.sb(n)]; this.align(); return r; } // xmin,xmax,ymin,ymax
  matrix(){
    this.align(); let a=1,d=1,b=0,c=0;
    if(this.ub(1)){ const n=this.ub(5); a=this.sb(n)/65536; d=this.sb(n)/65536; }
    if(this.ub(1)){ const n=this.ub(5); b=this.sb(n)/65536; c=this.sb(n)/65536; }
    const n=this.ub(5); const e=this.sb(n), f=this.sb(n); this.align();
    return [a,b,c,d,e,f];
  }
}
function indexSwf(D,body){
  D.body=body; D.bmRefs=new Map(); D.refsUnsure=false; D.tl=new Map(); D.playCache=new Map(); D.shapeCache.clear(); D.bmpCache.clear(); D.chars.clear(); D.names.clear();
  const nb=body[0]>>3; D.hdrLen=Math.ceil((5+nb*4)/8)+4; D.fps=(u16(body,D.hdrLen-4)/256)||24;
  D.tags=readTags(body,D.hdrLen,body.length);
  let maxId=0;
  for(const t of D.tags){
    if(DEFINE_CODES.has(t.code)){ const id=u16(body,t.hp); if(id>maxId) maxId=id;
      if(SHAPE_CODES[t.code]) D.chars.set(id,{kind:"shape",tag:t,ver:SHAPE_CODES[t.code]});
      else if(BITMAP_CODES.has(t.code)) D.chars.set(id,{kind:"bitmap",tag:t});
      else if(t.code===39) D.chars.set(id,{kind:"sprite",tag:t,kids:spriteKids(D,t)});
      else D.chars.set(id,{kind:"other",tag:t});
    } else if(t.code===76||t.code===56){
      let p=t.hp; const n=u16(body,p); p+=2;
      for(let i=0;i<n;i++){ const id=u16(body,p); p+=2; let e=p; while(body[e]) e++; D.names.set(id,new TextDecoder().decode(body.subarray(p,e))); p=e+1; }
    } else if(t.code===8) D.jpegTables=t;
  }
  D.maxId=maxId;
  // animations = sprites, each with the shapes it uses (including nested sprites), in timeline order
  const memo=new Map();
  const shapesOf=(id,seen=new Set())=>{
    if(memo.has(id)) return memo.get(id);
    if(seen.has(id)) return []; seen.add(id);
    const c=D.chars.get(id); let out=[];
    if(c?.kind==="shape") out=[id];
    else if(c?.kind==="sprite") for(const k of c.kids) for(const s of shapesOf(k,seen)) if(!out.includes(s)) out.push(s);
    memo.set(id,out); return out;
  };
  D.anims=[];
  for(const [id,c] of D.chars) if(c.kind==="sprite"){
    const shapes=shapesOf(id); if(!shapes.length) continue;
    D.anims.push({id,name:D.names.get(id)||"",shapes});
  }
  D.anims.sort((a,b)=>(!a.name)-(!b.name)||a.name.localeCompare(b.name)||a.id-b.id);
}
function spriteKids(D,t){
  const b=D.body, kids=[];
  for(const ct of readTags(b,t.hp+4,t.end)){
    if(ct.code===26||ct.code===70){
      let p=ct.hp; const f1=b[p++]; const f2=ct.code===70?b[p++]:0; p+=2;
      if(ct.code===70&&((f2&8)||((f2&16)&&(f1&2)))){ while(b[p]) p++; p++; }
      if(f1&2){ const id=u16(b,p); if(!kids.includes(id)) kids.push(id); }
    } else if(ct.code===4){ const id=u16(b,ct.hp); if(!kids.includes(id)) kids.push(id); }
  }
  return kids;
}
function parseShape(D,id,light=false){
  if(!light&&D.shapeCache.has(id)) return D.shapeCache.get(id);
  const c=D.chars.get(id), ver=c.ver, r=new BR(D.body,c.tag.hp);
  r.u16(); const bounds=r.rect(); if(ver===4){ r.rect(); r.u8(); }
  const colors=[], bitmaps=[];
  const color=(alpha)=>{ r.align(); const off=r.p; const b=D.body; const col=[b[off],b[off+1],b[off+2],alpha?b[off+3]:255]; colors.push({off,alpha}); r.p+=alpha?4:3; return col; };
  const fillStyle=()=>{
    const t=r.u8(), st={type:t};
    if(t===0) st.color=color(ver>=3);
    else if(t===0x10||t===0x12||t===0x13){
      st.matrix=r.matrix(); r.align(); st.spread=r.ub(2); r.ub(2); const n=r.ub(4); st.stops=[];
      for(let i=0;i<n;i++){ const ratio=r.u8(); st.stops.push({ratio,color:color(ver>=3)}); }
      if(t===0x13) st.focal=r.i16()/256;
    } else if(t>=0x40&&t<=0x43){ st.bitmap=r.u16(); st.matrix=r.matrix(); bitmaps.push(st.bitmap); }
    else throw new Error("unknown fill type "+t);
    return st;
  };
  const fillArray=()=>{ let n=r.u8(); if(n===255&&ver>=2) n=r.u16(); const a=[]; for(let i=0;i<n;i++) a.push(fillStyle()); return a; };
  const lineArray=()=>{
    let n=r.u8(); if(n===255) n=r.u16(); const a=[];
    for(let i=0;i<n;i++){
      const ls={width:r.u16()};
      if(ver===4){
        r.align(); r.ub(2); const join=r.ub(2), hasFill=r.ub(1); r.ub(3); r.ub(5); r.ub(1); r.ub(2); r.align();
        if(join===2) r.u16();
        if(hasFill){ const f=fillStyle(); ls.color=f.color||(f.stops?f.stops[0].color:[128,128,128,255]); }
        else ls.color=color(true);
      } else ls.color=color(ver>=3);
      a.push(ls);
    }
    return a;
  };
  const layers=[]; let fills=fillArray(), lines=lineArray();
  let layer={fills,lines,fe:fills.map(()=>[]),le:lines.map(()=>[])}; layers.push(layer);
  r.align(); let nf=r.ub(4), nl=r.ub(4);
  let x=0,y=0,f0=0,f1=0,ls=0;
  const add=light?()=>{}:(e)=>{
    if(f1) layer.fe[f1-1]?.push(e);
    if(f0) layer.fe[f0-1]?.push(e.cx===undefined?{x1:e.x2,y1:e.y2,x2:e.x1,y2:e.y1}:{x1:e.x2,y1:e.y2,cx:e.cx,cy:e.cy,x2:e.x1,y2:e.y1});
    if(ls) layer.le[ls-1]?.push(e);
  };
  for(;;){
    if(r.ub(1)){
      if(r.ub(1)){ // straight
        const n=r.ub(4)+2; let dx=0,dy=0;
        if(r.ub(1)){ dx=r.sb(n); dy=r.sb(n); } else if(r.ub(1)) dy=r.sb(n); else dx=r.sb(n);
        add({x1:x,y1:y,x2:x+dx,y2:y+dy}); x+=dx; y+=dy;
      } else {
        const n=r.ub(4)+2; const cx=x+r.sb(n), cy=y+r.sb(n), ax=cx+r.sb(n), ay=cy+r.sb(n);
        add({x1:x,y1:y,cx,cy,x2:ax,y2:ay}); x=ax; y=ay;
      }
    } else {
      const fl=r.ub(5); if(!fl) break;
      if(fl&1){ const n=r.ub(5); x=r.sb(n); y=r.sb(n); }
      if(fl&2) f0=r.ub(nf);
      if(fl&4) f1=r.ub(nf);
      if(fl&8) ls=r.ub(nl);
      if(fl&16){
        fills=fillArray(); lines=lineArray(); r.align(); nf=r.ub(4); nl=r.ub(4);
        layer={fills,lines,fe:fills.map(()=>[]),le:lines.map(()=>[])}; layers.push(layer);
      }
    }
  }
  const sh={id,ver,bounds,layers,colors,bitmaps};
  if(!light) D.shapeCache.set(id,sh); return sh;
}
function shapeBitmapRefs(D,id){
  if(D.bmRefs.has(id)) return D.bmRefs.get(id);
  let r; try{ r=parseShape(D,id,true).bitmaps; }catch(e){ console.warn("shape",id,e); r=null; D.refsUnsure=true; }
  D.bmRefs.set(id,r); return r||[];
}
async function bitmapCanvas(D,id){
  if(D.bmpCache.has(id)) return D.bmpCache.get(id);
  const c=D.chars.get(id); let cv=null;
  if(c&&c.kind==="bitmap"){
    const t=c.tag, b=D.body;
    try{
      if(t.code===20||t.code===36){
        let p=t.hp+2; const fmt=b[p], w=u16(b,p+1), h=u16(b,p+3); p+=5; let cts=0;
        if(fmt===3){ cts=b[p]+1; p++; }
        const data=await inflate(b.subarray(p,t.end)); const img=new ImageData(w,h), o=img.data, a2=t.code===36;
        if(fmt===5){
          for(let i=0,j=0;i<w*h;i++,j+=4){
            const A=a2?data[j]:255; let R=data[j+1],G=data[j+2],B=data[j+3];
            if(a2&&A>0&&A<255){ R=Math.min(255,R*255/A); G=Math.min(255,G*255/A); B=Math.min(255,B*255/A); }
            o[j]=R; o[j+1]=G; o[j+2]=B; o[j+3]=A;
          }
        } else if(fmt===3){
          const es=a2?4:3, stride=(w+3)&~3, base=cts*es;
          for(let y=0;y<h;y++) for(let x=0;x<w;x++){
            const k=data[base+y*stride+x]*es, j=(y*w+x)*4; let A=a2?data[k+3]:255, R=data[k],G=data[k+1],B=data[k+2];
            if(a2&&A>0&&A<255){ R=R*255/A; G=G*255/A; B=B*255/A; }
            o[j]=R; o[j+1]=G; o[j+2]=B; o[j+3]=A;
          }
        }
        cv=canvas(w,h); cv.getContext("2d").putImageData(img,0,0);
      } else { // JPEG-based
        let p=t.hp+2, alphaOff=-1;
        if(t.code===35||t.code===90){ alphaOff=u32(b,p); p+=4; if(t.code===90) p+=2; }
        let jpg=b.subarray(p, alphaOff>=0?p+alphaOff:t.end);
        if(t.code===6&&D.jpegTables){ const jt=b.subarray(D.jpegTables.hp,D.jpegTables.end-2); const m=new Uint8Array(jt.length+jpg.length-2); m.set(jt); m.set(jpg.subarray(2),jt.length); jpg=m; }
        if(jpg[0]===0xFF&&jpg[1]===0xD9&&jpg[2]===0xFF&&jpg[3]===0xD8) jpg=jpg.subarray(4);
        const bmp=await createImageBitmap(new Blob([jpg])); cv=canvas(bmp.width,bmp.height); const g=cv.getContext("2d"); g.drawImage(bmp,0,0);
        if(alphaOff>=0&&p+alphaOff<t.end){
          const al=await inflate(b.subarray(p+alphaOff,t.end)); const d=g.getImageData(0,0,cv.width,cv.height);
          for(let i=0;i<cv.width*cv.height;i++){ const A=al[i]; d.data[i*4+3]=A; if(A>0&&A<255) for(let k=0;k<3;k++) d.data[i*4+k]=Math.min(255,d.data[i*4+k]*255/A); }
          g.putImageData(d,0,0);
        }
      }
    }catch(e){ console.warn("bitmap",id,e); }
  }
  D.bmpCache.set(id,cv); return cv;
}
function linkEdges(edges){
  // join edges end-to-start into closed contours
  const key=(x,y)=>x+","+y, starts=new Map();
  edges.forEach((e,i)=>{ const k=key(e.x1,e.y1); if(!starts.has(k)) starts.set(k,[]); starts.get(k).push(i); });
  const used=new Uint8Array(edges.length), path=new Path2D();
  for(let i=0;i<edges.length;i++){
    if(used[i]) continue;
    let e=edges[i]; used[i]=1; path.moveTo(e.x1,e.y1);
    const sx=e.x1, sy=e.y1;
    for(let guard=0;guard<edges.length+1;guard++){
      if(e.cx===undefined) path.lineTo(e.x2,e.y2); else path.quadraticCurveTo(e.cx,e.cy,e.x2,e.y2);
      if(e.x2===sx&&e.y2===sy) break;
      const cand=starts.get(key(e.x2,e.y2)); let next=-1;
      if(cand) for(const j of cand) if(!used[j]){ next=j; break; }
      if(next<0) break;
      used[next]=1; e=edges[next];
    }
    path.closePath();
  }
  return path;
}
function rgba(c){ return `rgba(${c[0]},${c[1]},${c[2]},${(c[3]/255).toFixed(3)})`; }
/* q is a quality multiplier. q=1 is in-game size (one pixel per stage pixel),
   which is what everything saved into a .swf uses - never change that. Higher q
   is for looking at and exporting only: the art is vector, so drawing it bigger
   genuinely recovers detail instead of enlarging pixels. */
async function renderShape(D,id,q=1){
  const sh=parseShape(D,id); const [x0,x1,y0,y1]=sh.bounds;
  const tw=Math.max(1,x1-x0), th=Math.max(1,y1-y0);
  let sc=q/20; if(Math.max(tw,th)*sc>MAXPX) sc=MAXPX/Math.max(tw,th);
  const w=Math.max(1,Math.ceil(tw*sc)), h=Math.max(1,Math.ceil(th*sc));
  const cv=canvas(w,h), g=cv.getContext("2d");
  const base=new DOMMatrix([sc,0,0,sc,-x0*sc,-y0*sc]);
  for(const L of sh.layers){
    for(let i=0;i<L.fills.length;i++){
      const edges=L.fe[i]; if(!edges.length) continue;
      const st=L.fills[i], path=linkEdges(edges);
      g.setTransform(base);
      if(st.type===0){ g.fillStyle=rgba(st.color); g.fill(path,"evenodd"); }
      else if(st.stops){
        const m=st.matrix, det=m[0]*m[3]-m[1]*m[2];
        // how far this fill actually reaches, in shape space
        let bx0=1e9,by0=1e9,bx1=-1e9,by1=-1e9;
        for(const e of edges){
          const pts=e.cx===undefined?[[e.x1,e.y1],[e.x2,e.y2]]:[[e.x1,e.y1],[e.cx,e.cy],[e.x2,e.y2]];
          for(const [px,py] of pts){ if(px<bx0)bx0=px; if(px>bx1)bx1=px; if(py<by0)by0=py; if(py>by1)by1=py; }
        }
        if(bx1<bx0) continue;
        const stop=(gr)=>{ for(const s of st.stops) gr.addColorStop(Math.max(0,Math.min(1,s.ratio/255)), rgba(s.color)); return gr; };
        g.save(); g.clip(path,"evenodd");
        if(st.type===0x10){
          // Map the gradient's own axis into shape space and paint there. Flash
          // art often carries a very squashed gradient matrix, and transforming
          // the canvas then filling a fixed box leaves most of the shape unpainted.
          const pt=(x,y)=>[m[0]*x+m[2]*y+m[4], m[1]*x+m[3]*y+m[5]];
          const p0=pt(-16384,0), p1=pt(16384,0);
          if(Math.hypot(p1[0]-p0[0],p1[1]-p0[1])<1e-6){
            g.fillStyle=rgba(st.stops[st.stops.length-1].color);          // collapsed to a point
          } else g.fillStyle=stop(g.createLinearGradient(p0[0],p0[1],p1[0],p1[1]));
          g.fillRect(bx0-1,by0-1,bx1-bx0+2,by1-by0+2);
        } else if(Math.abs(det)>1e-12){
          g.transform(...m);
          // cover the clipped area: carry its corners back into gradient space
          const inv=(x,y)=>[(m[3]*(x-m[4])-m[2]*(y-m[5]))/det, (-m[1]*(x-m[4])+m[0]*(y-m[5]))/det];
          let gx0=1e9,gy0=1e9,gx1=-1e9,gy1=-1e9;
          for(const [px,py] of [[bx0,by0],[bx1,by0],[bx0,by1],[bx1,by1]]){
            const q=inv(px,py);
            if(q[0]<gx0)gx0=q[0]; if(q[0]>gx1)gx1=q[0]; if(q[1]<gy0)gy0=q[1]; if(q[1]>gy1)gy1=q[1];
          }
          g.fillStyle=stop(g.createRadialGradient((st.focal||0)*16384,0,0,0,0,16384));
          g.fillRect(gx0-1,gy0-1,gx1-gx0+2,gy1-gy0+2);
        }
        g.restore();
      } else if(st.bitmap!==undefined){
        const bmp=await bitmapCanvas(D,st.bitmap); if(!bmp) continue;
        const pat=g.createPattern(bmp,(st.type&1)?"no-repeat":"repeat"); pat.setTransform(new DOMMatrix(st.matrix));
        g.imageSmoothingEnabled=st.type<0x42; g.fillStyle=pat; g.fill(path,"evenodd"); g.imageSmoothingEnabled=true;
      }
    }
    for(let i=0;i<L.lines.length;i++){
      const edges=L.le[i]; if(!edges.length) continue;
      const p=new Path2D(); let lx=NaN,ly=NaN;
      for(const e of edges){ if(e.x1!==lx||e.y1!==ly) p.moveTo(e.x1,e.y1); if(e.cx===undefined) p.lineTo(e.x2,e.y2); else p.quadraticCurveTo(e.cx,e.cy,e.x2,e.y2); lx=e.x2; ly=e.y2; }
      g.setTransform(base); g.lineWidth=Math.max(L.lines[i].width,1/sc); g.lineCap="round"; g.lineJoin="round";
      g.strokeStyle=rgba(L.lines[i].color); g.stroke(p);
    }
  }
  g.setTransform(1,0,0,1,0,0);
  return {cv,w,h,sc};
}
function readCx(r){
  r.align(); const hasAdd=r.ub(1), hasMult=r.ub(1), n=r.ub(4), m=[256,256,256,256], a=[0,0,0,0];
  if(hasMult) for(let i=0;i<4;i++) m[i]=r.sb(n);
  if(hasAdd) for(let i=0;i<4;i++) a[i]=r.sb(n);
  r.align(); return [...m,...a];
}
function timeline(D,id){
  if(D.tl.has(id)) return D.tl.get(id);
  const c=D.chars.get(id); if(!c||c.kind!=="sprite"){ D.tl.set(id,null); return null; }
  const b=D.body, dl=new Map(), frames=[], labels=[]; let fi=0;
  const snap=()=>[...dl.entries()].sort((x,y)=>x[0]-y[0]).map(([d,e])=>({...e,depth:d}));
  for(const t of readTags(b,c.tag.hp+4,c.tag.end)){
    if(t.code===1){ frames.push(snap()); fi++; }
    else if(t.code===43){ let e=t.hp; while(b[e]) e++; labels[fi]=new TextDecoder().decode(b.subarray(t.hp,e)); }
    else if(t.code===26||t.code===70){
      let p=t.hp; const f1=b[p++], f2=t.code===70?b[p++]:0, depth=u16(b,p); p+=2;
      if(t.code===70&&((f2&8)||((f2&16)&&(f1&2)))){ while(b[p]) p++; p++; }
      let cid=null; if(f1&2){ cid=u16(b,p); p+=2; }
      const r=new BR(b,p); let m=null, cx=null;
      try{ if(f1&4) m=r.matrix(); if(f1&8) cx=readCx(r); }catch(e){}
      const prev=dl.get(depth);
      if(f1&1){
        if(!prev&&cid==null) continue;
        const e=prev?{...prev}:{id:cid,m:[1,0,0,1,0,0],cx:null,start:fi};
        if(cid!=null&&(!prev||prev.id!==cid)){ e.id=cid; e.start=fi; }
        if(m) e.m=m; if(cx) e.cx=cx; dl.set(depth,e);
      } else if(cid!=null) dl.set(depth,{id:cid,m:m||[1,0,0,1,0,0],cx,start:fi});
    }
    else if(t.code===28){ dl.delete(u16(b,t.hp)); }
    else if(t.code===5){ dl.delete(u16(b,t.hp+2)); }
    else if(t.code===4){ const cid=u16(b,t.hp), depth=u16(b,t.hp+2); let m=[1,0,0,1,0,0]; try{ m=new BR(b,t.hp+4).matrix(); }catch(e){} dl.set(depth,{id:cid,m,cx:null,start:fi}); }
  }
  if(!frames.length) frames.push(snap());
  const tl={frames,labels,count:frames.length};
  D.tl.set(id,tl); return tl;
}
function playLength(D,id,depth=0){
  const tl=timeline(D,id); if(!tl) return 1;
  if(tl.count>1||depth>8) return tl.count;
  let L=1; for(const e of tl.frames[0]) if(D.chars.get(e.id)?.kind==="sprite") L=Math.max(L,e.start+playLength(D,e.id,depth+1));
  return L;
}
function walkSprite(D,id,T,M,cx,visit,depth=0){
  const tl=timeline(D,id); if(!tl||depth>10) return;
  const fi=tl.count===1?0:((T%tl.count)+tl.count)%tl.count;
  for(const e of tl.frames[fi]){
    const c=D.chars.get(e.id); if(!c) continue;
    const M2=M.multiply(new DOMMatrix(e.m)), cx2=cxCompose(cx,e.cx);
    if(c.kind==="shape") visit(e.id,M2,cx2);
    else if(c.kind==="sprite") walkSprite(D,e.id,(tl.count===1?T:fi)-e.start,M2,cx2,visit,depth+1);
  }
}
function cxCompose(p,c){
  if(!p) return c; if(!c) return p;
  return [0,1,2,3].map(i=>p[i]*c[i]/256).concat([0,1,2,3].map(i=>c[4+i]*p[i]/256+p[4+i]));
}
function tinted(cv,cx){
  let m=tintCache.get(cv); if(!m){ m=new Map(); tintCache.set(cv,m); }
  const key=cx.join(","); if(m.has(key)) return m.get(key);
  const t=canvas(cv.width,cv.height), g=t.getContext("2d"); g.drawImage(cv,0,0);
  const d=g.getImageData(0,0,t.width,t.height), p=d.data;
  for(let i=0;i<p.length;i+=4) for(let k=0;k<4;k++) p[i+k]=Math.max(0,Math.min(255,p[i+k]*cx[k]/256+cx[4+k]));
  g.putImageData(d,0,0); m.set(key,t); return t;
}
async function openArt(buf){
  const u=new Uint8Array(buf), body=u[0]===67?await inflate(u.subarray(8)):u.subarray(8);
  const D={chars:new Map(),names:new Map(),shapeCache:new Map(),bmpCache:new Map()};
  indexSwf(D,body); return D;
}
