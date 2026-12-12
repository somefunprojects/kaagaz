"""Mutation run for the save path (note 10, section 7).

Each entry puts one deliberate defect into view/filestore/local.go, runs the
enumeration and the fake-file-system tests, and puts the file back. A defect
that no test notices is printed as SURVIVED. Run from the repository root:

    python3 view/filestore/testdata/mutate.py

It edits local.go in place while it runs and restores it at the end, also on
an interrupt; do not edit the file meanwhile.
"""
import os
import subprocess

root = os.getcwd()
p = os.path.join(root, 'view', 'filestore', 'local.go')
orig = open(p).read()

M = [
    ("temp not synced before the commit", [('full, err := s.FullSync(T)', 'full, err := true, error(nil)')]),
    ("proof without the hash", [('if _, h, _, e := readFd(bg, s, F, false); e == nil && h == expect.Hash {', 'if true {')]),
    ("proof without the inode check", [('ds.sameFile(stF) && ds.nlink == 1 &&', 'ds.nlink == 1 &&')]),
    ("proof without the link count", [('ds.sameFile(stF) && ds.nlink == 1 &&', 'ds.sameFile(stF) &&')]),
    ("proof without the attribute comparison", [('ds.mode == st0.mode && ds.uid == st0.uid && ds.gid == st0.gid && ds.flags == st0.flags {', 'true {')]),
    ("old file deleted although the name does not hold ours", [('if be == nil && bs.sameFile(ts) && e == nil && ds.kind == Regular', 'if _, _ = bs, be; e == nil && ds.kind == Regular')]),
    ("no last look", [('if st1 != st0 || stF1 != stF {', 'if _ = stF1; false {')]),
    ("last look without the descriptor", [('if st1 != st0 || stF1 != stF {', 'if _ = stF1; st1 != st0 {')]),
    ("no re-hash on rename volumes", [('if err := lastLook(!vol.swap); err != nil {', 'if err := lastLook(false); err != nil {')]),
    ("re-hash before the looks swapped back (looks first)", [('\t\tif rehash { // first, so that the looks at the name come last\n\t\t\t_, h, _, err := readFd(ctx, s, F, false)\n\t\t\tif err != nil {\n\t\t\t\treturn err\n\t\t\t}\n\t\t\tif h != expect.Hash {\n\t\t\t\treturn &ChangedError{Note: "it changed during the save"}\n\t\t\t}\n\t\t}\n', ''),
                                                           ('\t\treturn ctx.Err()\n\t}\n\tif err := lastLook(!vol.swap)', '\t\tif rehash {\n\t\t\t_, h, _, err := readFd(ctx, s, F, false)\n\t\t\tif err != nil {\n\t\t\t\treturn err\n\t\t\t}\n\t\t\tif h != expect.Hash {\n\t\t\t\treturn &ChangedError{Note: "it changed during the save"}\n\t\t\t}\n\t\t}\n\t\treturn ctx.Err()\n\t}\n\tif err := lastLook(!vol.swap)')]),
    ("hints returned without reading back", [('if e1 == nil && e2 == nil && h == new && bs == hst && bs.sameFile(own) {', 'if e1 == nil && e2 == nil && bs.sameFile(own) {')]),
    ("Already does not sync", [('f1, e1 := s.FullSync(F)\n\t\tf2, e2 := s.FullSync(t.D)', 'f1, e1 := true, error(nil)\n\t\tf2, e2 := true, error(nil)')]),
    ("directory not synced, still reported durable", [('f2, e2 := s.FullSync(t.D)\n\tres.Durable = full && f2 && e2 == nil\n\tl.readBack(bg, s, t, T, ts, new, &res)\n\treturn res, nil\n}\n\n// readBack', 'f2, e2 := true, error(nil)\n\tres.Durable = full && f2 && e2 == nil\n\tl.readBack(bg, s, t, T, ts, new, &res)\n\treturn res, nil\n}\n\n// readBack')]),
    ("recovery copy's name not synced before the overwrite", [('\tif _, err := s.FullSync(S); err != nil {\n\t\treturn noCopy(err)\n\t}\n', '')]),
    ("recovery copy's content not synced before the overwrite", [('\tif _, err := s.FullSync(rec.fd); err != nil {\n\t\treturn noCopy(err)\n\t}\n', '')]),
    ("overwrite without the last hash", [('if err == nil && cur != expect.Hash {', 'if false {')]),
    ("overwrite without the read back", [('\tif h != new {\n\t\treturn damaged(', '\tif false {\n\t\treturn damaged(')]),
    ("overwrite restores the whole mode", [('post.mode != ws.mode && post.mode == ws.mode&^0o6000 {', 'post.mode != ws.mode {')]),
    ("swap back when the proof fails (undo)", [('\t\tcase e == nil:\n\t\t\tres.Displaced = Leftover{', '\t\tcase e == nil:\n\t\t\ts.Renameat(t.D, tc, t.b, renameSwap)\n\t\t\tres.Displaced = Leftover{')]),
    ("displaced file deleted without proof", [('\t\tcase proven:', '\t\tcase proven || true:')]),
    ("leftovers: no age rule", [('\t\tif l.young(s, st) {', '\t\tif false {')]),
    ("leftovers: no lock", [('if s.TryLock(fd, true) != nil {', 'if false {')]),
    ("clone not bound to our descriptor", [('if cerr != nil || cs.kind != Regular || cs.nlink != 1 || cs.sameFile(st0) || cs.btime != st0.btime {', 'if cerr != nil {'),
                                           ('if err != nil || ts.kind != Regular || ts.nlink != 1 || (cloned && !ts.sameFile(tmp.st)) {', 'if err != nil {')]),
    ("complete temp not bound before the commit", [('if cs, err := s.Fstatat(t.D, tc); err != nil || !cs.sameFile(ts) || cs.nlink != 1 {\n\t\treturn res, fmt.Errorf("the temporary file %s was replaced by another program; nothing was saved", tc)\n\t}\n\n\t// Last look,', 'if false {\n\t}\n\n\t// Last look,')]),
    ("partial temp classed as displaced", [("\t\t\tredundant = isCur || hk == c.ln.expect || hst.size == 0\n\t\t\tlf.Class = LeftoverPartial", "\t\t\tredundant = isCur || hk == c.ln.expect || hst.size == 0\n\t\t\tlf.Class = LeftoverDisplaced")]),
    ("leftover deleted when it merely has the right name", [('redundant = isCur || hk == c.ln.expect\n\t\t\tlf.Class = LeftoverDisplaced', 'redundant = true\n\t\t\tlf.Class = LeftoverDisplaced')]),
    ("leftovers not looked for beside a link that replaced the file", [('\tfor i, lk := range t.links {\n\t\tif fd, err := s.OpenDir(lk.dir); err == nil {', '\tfor i, lk := range t.links[:0] {\n\t\tif fd, err := s.OpenDir(lk.dir); err == nil {')]),
    ("recovery copy matched by path only", [('if ok && (ln.keys[0] == ikey || pkeys[ln.keys[1]]) {', 'if _ = ikey; ok && (pkeys[ln.keys[1]]) {')]),
    ("reads without looking at the kind", [('\tif st.kind != Regular {\n\t\treturn -1, st, &RefusedError{Kind: ErrNotRegular, Why: "it is " + st.kind.String()}\n\t}\n\tfd, err = s.Openat(t.D, name, openRead, 0)', '\tfd, err = s.Openat(t.D, name, openRead, 0)'),
                                           ('if err != nil || fst.kind != Regular || !fst.sameFile(st) {', 'if err != nil || !fst.sameFile(st) {'),
                                           ('\t\tif st1.kind != Regular {\n\t\t\treturn nil, h, st, &RefusedError{Kind: ErrNotRegular, Why: "it is " + st1.kind.String()}\n\t\t}\n', '')]),
    ("commit by plain rename on an exchange volume", [('swapped := vol.swap\n', 'swapped := false\n')]),
    ("exclusive create replaced by plain rename", [('\tif vol.excl {\n\t\terr = s.Renameat(t.D, tc, t.b, renameExcl)', '\tif false {\n\t\terr = s.Renameat(t.D, tc, t.b, renameExcl)')]),
    ("attributes not verified on the replacement", [('if ts.mode != st0.mode || ts.uid != st0.uid || ts.gid != st0.gid || ts.flags != st0.flags {', 'if false {')]),
    ("group not given to the replacement", [('\tif ts.gid != st0.gid {\n\t\tif err := s.Fchgrp(T, st0.gid); err != nil {', '\tif false {\n\t\tif err := s.Fchgrp(T, st0.gid); err != nil {')]),
    ("own temp with an inherited ACL left behind", [('\tif s.Unprotect(fd) == nil {\n\t\ts.Unlinkat(o.dirfd, o.name, o.st)\n\t}', '\tif false {\n\t}')]),
    ("file with other hard links replaced", [('\tcase st0.nlink > 1:\n\t\twhy =', '\tcase false:\n\t\twhy =')]),
    ("another user's file replaced", [('\tcase st0.uid != s.Euid():\n\t\twhy =', '\tcase false:\n\t\twhy =')]),
    ("read-only file replaced", [('\tif err := s.Faccessat(t.D, t.b); err != nil {\n\t\tswitch {', '\tif err := s.Faccessat(t.D, t.b); err != nil && false {\n\t\tswitch {')]),
    ("locked file not refused up front", [('\tcase st0.flags&immutableFlags != 0:\n\t\treturn res, refuse(ErrReadOnly, "locked", nil)', '\tcase false:\n\t\treturn res, refuse(ErrReadOnly, "locked", nil)')]),
]

survived = []
try:
    for name, reps in M:
        src = orig
        ok = True
        for a, b in reps:
            if src.count(a) < 1:
                ok = False
                break
            i = src.index(a)
            src = src[:i] + b + src[i + len(a):]
        if not ok:
            print('NOT FOUND:', name)
            survived.append(name + ' (not applied)')
            continue
        open(p, 'w').write(src)
        r = subprocess.run(['go', 'test', '-count=1', '-timeout', '120s', './view/filestore/', '-run', 'TestEnum|TestFake'], cwd=root, capture_output=True, text=True)
        out = r.stdout + r.stderr
        if r.returncode == 0:
            print('SURVIVED:', name)
            survived.append(name)
        elif 'FAIL' not in out or '[build failed]' in out or 'vet:' in out:
            print('DOES NOT COMPILE:', name, '|', out[:300].replace('\n', ' '))
            survived.append(name + ' (does not compile)')
        else:
            which = sorted(set(l.split()[2] for l in out.splitlines() if l.startswith('--- FAIL')))
            print('killed:  ', name, '|', ','.join(which))
finally:
    open(p, 'w').write(orig)
print(len(M) - len(survived), 'of', len(M), 'mutations killed')
