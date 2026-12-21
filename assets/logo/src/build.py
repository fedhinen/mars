import math
RUST, INK, MOON = "#C2410C", "#1C1C1C", "#1C1C1C"
RUST_D, MOON_D, INK_D = "#F0703A", "#ECECEC", "#FFFFFF"
f=lambda v:f"{v:.2f}".rstrip("0").rstrip(".")
def circ(cx,cy,r): return f"M{f(cx-r)} {f(cy)}a{f(r)} {f(r)} 0 1 0 {f(2*r)} 0a{f(r)} {f(r)} 0 1 0 {f(-2*r)} 0Z"
def bitten(P,r1,C,r2):
    dx,dy=C[0]-P[0],C[1]-P[1]; d=math.hypot(dx,dy)
    a=(r1*r1-r2*r2+d*d)/(2*d); h=math.sqrt(r1*r1-a*a)
    ux,uy=dx/d,dy/d; bx,by=P[0]+a*ux,P[1]+a*uy
    p1=(bx+h*uy,by-h*ux); p2=(bx-h*uy,by+h*ux)
    return (f"M{f(p1[0])} {f(p1[1])}A{f(r1)} {f(r1)} 0 1 0 {f(p2[0])} {f(p2[1])}A{f(r2)} {f(r2)} 0 0 1 {f(p1[0])} {f(p1[1])}Z")
def symbol(small=False, s=1.0, ox=0, oy=0):
    # planet r84 at (117,139); moon r30 at 45deg; gap 12. Small cut: bigger moon + gap.
    P,r1=(117,139),84
    if small: rm,gap,dist=36,16,112
    else: rm,gap,dist=30,12,107.48
    M=(P[0]+dist/math.sqrt(2),P[1]-dist/math.sqrt(2))
    T=lambda p:(ox+p[0]*s,oy+p[1]*s)
    planet=bitten(T(P),r1*s,T(M),(rm+gap)*s)
    moon=circ(*T(M),rm*s)
    return planet,moon
# --- wordmark, stroke 24, x-height 120, baseline y=120, letter coords
t=24
def rect(x,y,w,h): return f"M{f(x)} {f(y)}h{f(w)}v{f(h)}h{f(-w)}Z"
def sector(cx,cy,ro,ri,a0,a1):
    # annular sector from a0 to a1 degrees (screen coords, clockwise positive), a1>a0
    p=lambda r,a:(cx+r*math.cos(math.radians(a)),cy+r*math.sin(math.radians(a)))
    large=1 if (a1-a0)>180 else 0
    o0,o1,i1,i0=p(ro,a0),p(ro,a1),p(ri,a1),p(ri,a0)
    return (f"M{f(o0[0])} {f(o0[1])}A{f(ro)} {f(ro)} 0 {large} 1 {f(o1[0])} {f(o1[1])}"
            f"L{f(i1[0])} {f(i1[1])}A{f(ri)} {f(ri)} 0 {large} 0 {f(i0[0])} {f(i0[1])}Z")
def ring(cx,cy,ro,ri): return circ(cx,cy,ro)+" "+circ(cx,cy,ri)  # evenodd per glyph path

def wordmark():
    P=[]; x=0
    P+= [rect(x,0,t,120), sector(x+44,44,44,20,180,360), rect(x+64,44,t,76), sector(x+108,44,44,20,180,360), rect(x+128,44,t,76)]; x+=152+19
    A=[ring(x+60,60,60,36)]; P+=[rect(x+96,0,t,120)]; x+=120+18
    P+= [rect(x,0,t,120), sector(x+56,56,56,32,180,270), rect(x+56,0,26,t)]; x+=82+16
    # s: left half-ring top, right half-ring bottom, flat bars
    P+= [sector(x+36,36,36,12,90,270), rect(x+36,0,48,t), rect(x+35,48,18,t),
         sector(x+52,84,36,12,270,450), rect(x+4,96,49,t)]; x+=88
    return P,A,x
def wm_svg(P,A,s,ox,oy,color):
    tr=f'transform="translate({f(ox)} {f(oy)}) scale({f(s)})"'
    return (f'<g {tr} fill="{color}"><path d="{" ".join(P)}"/><path fill-rule="evenodd" d="{" ".join(A)}"/></g>')
def sym_svg(small,s,ox,oy,pc,mc):
    pl,mo=symbol(small,s,ox,oy)
    return f'<path fill="{pc}" d="{pl}"/><path fill="{mc}" d="{mo}"/>'
def doc(vb,body,title="mars logo"):
    return f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="{vb}"><title>{title}</title>{body}</svg>\n'
import os; out=os.path.join(os.path.dirname(os.path.abspath(__file__)),"..")+"/"
def w(n,s): open(out+n,"w").write(s)
P,A,W=wordmark()
# symbol bbox (normal): planet x 33..201,y 55..223 ; moon (193,63) r30 -> x..223, y 33..
for theme,(pc,mc,ic) in {"":(RUST,MOON,INK),"-dark":(RUST_D,MOON_D,INK_D)}.items():
    w(f"mars-symbol{theme}.svg",doc("0 0 256 256",sym_svg(False,1,0,0,pc,mc)))
    w(f"mars-symbol-small{theme}.svg",doc("0 0 256 256",sym_svg(True,1,0,0,pc,mc)))
    # horizontal: symbol bbox x33..223 y33..223 (190). wordmark xh=0.5*190=95 -> s=95/120
    s=0.5; ws=190*s/120*1.0
    ws=0.8; xh=120*ws
    body=sym_svg(False,1,-33,-33,pc,mc)+wm_svg(P,A,ws,190+44,(190-xh)/2+12,ic)
    w(f"mars-horizontal{theme}.svg",doc(f"0 0 {f(190+44+W*ws)} 190",body))
    # stacked
    sw=1.0; ww=W*sw; Wt=max(190,ww)
    body=sym_svg(False,1,(Wt-190)/2-33,-33,pc,mc)+wm_svg(P,A,sw,(Wt-ww)/2,190+48,ic)
    w(f"mars-stacked{theme}.svg",doc(f"0 0 {f(Wt)} {190+48+120}",body))
    w(f"mars-wordmark{theme}.svg",doc(f"0 0 {f(W)} 120",wm_svg(P,A,1,0,0,ic)))
print("W",W)
