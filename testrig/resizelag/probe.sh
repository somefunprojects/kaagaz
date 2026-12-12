#!/bin/bash
# What the macOS guest can capture: screencapture timing, and an in-process grab.
set -x
sw_vers; system_profiler SPDisplaysDataType 2>/dev/null | grep -i 'resolution\|refresh\|metal\|chipset' 
time screencapture -x /tmp/rl_a.png; ls -la /tmp/rl_a.png
cat > /tmp/rl_grab.m <<'OBJ'
#import <Foundation/Foundation.h>
#import <CoreGraphics/CoreGraphics.h>
#include <dlfcn.h>
typedef CGImageRef (*F)(CGRect, uint32_t, uint32_t, uint32_t);
int main(){ F f=(F)dlsym(RTLD_DEFAULT,"CGWindowListCreateImage"); printf("sym %p preflight %d\n", f, CGPreflightScreenCaptureAccess());
 if(!f) return 1; NSDate *t=[NSDate date]; int n=0; for(int i=0;i<30;i++){ CGImageRef im=f(CGRectInfinite,1,0,0); if(im){n++; if(i==0) printf("img %zux%zu\n",CGImageGetWidth(im),CGImageGetHeight(im)); CGImageRelease(im);} }
 printf("ok %d/30 in %.1f ms each\n", n, -[t timeIntervalSinceNow]*1000/30); return 0; }
OBJ
clang -fobjc-arc -framework Foundation -framework CoreGraphics -o /tmp/rl_grab /tmp/rl_grab.m && /tmp/rl_grab
