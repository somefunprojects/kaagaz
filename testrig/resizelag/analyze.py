#!/usr/bin/env python3
"""Reads run.sh's output (stdin or a file) and prints, per mode, the trace's
per-step latencies and the grabs' disagreement runs. Measurement aid."""
import re, sys, statistics as st

FRAME = 1000 / 60

def pct(v, p):
    if not v:
        return float('nan')
    s = sorted(v)
    i = max(0, min(len(s) - 1, int(-(-p * len(s) // 100)) - 1))
    return s[i]

def sections(text):
    cur, kind, out = None, None, {}
    for line in text.splitlines():
        m = re.match(r'=== (MODE|TRACE|SAMPLES|END) (.*)', line)
        if m:
            kind, cur = m.group(1), m.group(2)
            out.setdefault(cur, {'MODE': [], 'TRACE': [], 'SAMPLES': []})
            continue
        if cur and kind in ('MODE', 'TRACE', 'SAMPLES'):
            out[cur][kind].append(line)
    return out

def trace_steps(lines):
    ev = []
    for l in lines:
        p = l.split()
        if len(p) < 2 or not p[0].isdigit():
            continue
        ev.append((int(p[0]) / 1000.0, p[1], [float(x) for x in p[2:]]))
    drag = next((e for e in ev if e[1] == 'drag'), None)
    t0, t1 = (drag[2][0] / 1000.0, drag[2][1] / 1000.0) if drag else (0, 1e18)
    steps, prev = [], None
    for i, (t, n, a) in enumerate(ev):
        if n != 'layout' or t < t0:
            continue
        g = tuple(round(x, 1) for x in a)
        if g == prev:
            continue
        prev = g
        def nxt(name, pred=lambda a: True, after=t):
            for (u, m, b) in ev[i:]:
                if u >= after and m == name and pred(b):
                    return u
            return None
        w = a[2]
        paint = nxt('host_paint')
        sync = nxt('sync_run')
        place = nxt('native_setframe', lambda b: abs(b[2] - w) < 0.6 and abs(b[0] - a[0]) < 0.6)
        gio = nxt('gio_frame_end', lambda b: abs(b[0] - w) <= 1.0, after=place or t) if place else None
        steps.append(dict(t=t, paint=paint, sync=sync, place=place, gio=gio))
    return steps, t0, t1

def report(name, d):
    print(f'## {name}')
    for l in d['MODE']:
        if l.startswith(('INFO', 'GRABS', 'DRAG', 'RUNS')):
            print('  ' + l)
    steps, t0, t1 = trace_steps(d['TRACE'])
    print(f'  steps (pane geometry changes after the drag began): {len(steps)}')
    rows = [('layout->host paint', 't', 'paint'), ('layout->fyne.Do(sync) runs', 't', 'sync'),
            ('layout->view placed (native setFrame)', 't', 'place'), ('layout->Gio frame at new size', 't', 'gio'),
            ('host paint->view placed', 'paint', 'place'), ('host paint->Gio frame at new size', 'paint', 'gio')]
    for label, a, b in rows:
        v = [s[b] - s[a] for s in steps if s[a] is not None and s[b] is not None]
        miss = sum(1 for s in steps if s[b] is None)
        if v:
            print(f'  {label:40s} median {st.median(v):7.1f} ms ({st.median(v)/FRAME:5.2f} fr)  p95 {pct(v,95):7.1f} ms ({pct(v,95)/FRAME:5.2f} fr)  n={len(v)} missing={miss}')
        else:
            print(f'  {label:40s} none (missing={miss})')
    # Grabs: disagreement runs, and their kinds/amounts.
    ss = []
    for l in d['SAMPLES']:
        p = l.split()
        if len(p) < 3 or not all('=' in x for x in p[2:]):
            continue
        kv = dict(x.split('=') for x in p[2:])
        ss.append((float(p[0]), p[1], {k: int(v) for k, v in kv.items()}))
    runs, cur = [], None
    for t, s, kv in ss:
        if s != 'ok' and cur is None:
            cur = [t, s, kv]
        elif s == 'ok' and cur is not None:
            runs.append((cur[0], t - cur[0], cur[1]))
            cur = None
    if cur:
        runs.append((cur[0], ss[-1][0] - cur[0], cur[1] + '(unended)'))
    kinds = {}
    for _, dur, k in runs:
        kinds.setdefault(k, []).append(dur)
    for k, v in kinds.items():
        print(f'  grabs: {len(v):3d} runs of {k:22s} median {st.median(v):7.1f} ms ({st.median(v)/FRAME:5.2f} fr)  max {max(v):7.1f} ms ({max(v)/FRAME:5.2f} fr)')
    strip = [kv['green'] for _, s, kv in ss if 'stripL' in s] + [kv['rgreen'] for _, s, kv in ss if 'stripR' in s]
    if strip:
        print(f'  strip widths px: median {st.median(strip)} max {max(strip)}')

text = open(sys.argv[1]).read() if len(sys.argv) > 1 else sys.stdin.read()
for name, d in sections(text).items():
    report(name, d)
