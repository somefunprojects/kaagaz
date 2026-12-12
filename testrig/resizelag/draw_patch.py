# The from-host 26d experiment (draw before commit), applied to the guest copy only:
#   scripts/macvm run 'python3 testrig/resizelag/draw_patch.py; testrig/resizelag/run.sh split:-nsevent,-rightfirst'
import os, sys
if not os.getcwd().startswith('/Users/admin/work/'):
    sys.exit('draw_patch.py: the macOS guest copy only (scripts/macvm run)')
p='backend/giosurface/view_darwin.m'; s=open(p).read()
old='''		[v setFrame:f];
'''
new='''		[v setFrame:f];
		v.layer.contentsGravity = kCAGravityTopLeft; // EXPERIMENT: draw before commit
		[v.layer displayIfNeeded];
'''
assert s.count(old)==1; s=s.replace(old,new); open(p,'w').write(s); print("patched")
