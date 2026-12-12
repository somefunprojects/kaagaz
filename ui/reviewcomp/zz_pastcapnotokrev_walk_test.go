package reviewcomp

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// Review of "a patch refuses wherever PatchCap is not ok" (reviewer,
// 2026-12-07): random walks whose changes include what earlier walks
// lacked: line endings alone (CRLF/LF), the byte order mark alone, a
// hidden character or a look-alike letter on one line (changed lines no
// part of which binds live), with marks (Patch, not a reload) and file
// folds between reloads, marks kept across reloads (one store), MaxFiles
// 1..4. After every step the patched review answers IsPastCap /
// IsPastCapCopy and guards each clean tab as a rebuild does (sbRig.check).

var pnrFiles = []string{"a.go", "b.go", "c.go", "d.go", "e.go", "a_test.go", "b_test.go"}

var pnrBOM = "\uFEFF"

func pnrCRLF(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")
}

func pnrLF(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// pnrDoc is buildReviewDocWithDeletes with one store across reloads (marks kept).
func pnrDoc(t *testing.T, store reviewdoc.Store, oldFiles, newFiles map[string]string) *reviewdoc.Session {
	t.Helper()
	root := t.TempDir()
	write := func(files map[string]string) {
		for rel, body := range files {
			p := filepath.Join(root, rel)
			if body == "\x00gone" {
				_ = os.Remove(p)
				continue
			}
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(oldFiles)
	baseID := gitCommitBase(t, root)
	write(newFiles)
	cs, err := changeset.Load(context.Background(), root, baseID, "", changeset.Options{Git: diskGit})
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := reviewdoc.Open(store, l, reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return sess
}

type pnrRig struct {
	*sbRig
	store reviewdoc.Store
	sess  *reviewdoc.Session
	steps []string // T: patched; R(reason): refused
}

func (r *pnrRig) reloadNow(what string) {
	r.sess = pnrDoc(r.t, r.store, r.old, r.now)
	next := r.sess.Doc()
	if _, ok := r.patched.PatchReload(r.opts, PlanReload(r.doc, next)); ok {
		r.taken++
		r.steps = append(r.steps, "T")
	} else {
		r.refused++
		r.steps = append(r.steps, "R("+r.patched.Refusal()+")")
		r.patched.Update(next, r.opts)
	}
	r.doc = next
	r.check(what)
}

// variant: the text of file p, from its base text, changed as kind says.
func pnrVariant(base, kind string, gen int) string {
	switch kind {
	case "endings":
		if strings.Contains(base, "\r\n") {
			return pnrLF(base)
		}
		return pnrCRLF(base)
	case "bom":
		if strings.HasPrefix(base, pnrBOM) {
			return strings.TrimPrefix(base, pnrBOM)
		}
		return pnrBOM + base
	case "hidden":
		return strings.Replace(base, "{ return 0 }", "{ return 0 } // \u200b", 1)
	case "lookalike":
		return strings.Replace(base, "{ return 0 }", "{ return 0 } // \u0430", 1)
	}
	return base
}

var pnrKinds = []string{"endings", "bom", "hidden", "lookalike", "lines"}

func pnrWalk(t *testing.T, seed int64, steps int) {
	rng := rand.New(rand.NewSource(seed))
	max := 1 + rng.Intn(4)
	r := &pnrRig{sbRig: &sbRig{t: t, old: map[string]string{}, now: map[string]string{}, opts: Options{MaxFiles: max}}, store: reviewdoc.NewMemStore()}
	r.bufs = &memBuffers{docs: map[string]*view.Document{}}
	hist := []string{fmt.Sprintf("max=%d", max)}
	defer func() {
		if t.Failed() || os.Getenv("PNR_HIST") != "" {
			t.Logf("seed %d history: %s", seed, strings.Join(hist, "; "))
		}
		if os.Getenv("PNR_COUNT") != "" {
			fmt.Printf("PNR %d taken=%d refused=%d failed=%v steps=%s\n", seed, r.taken, r.refused, t.Failed(), strings.Join(r.steps, "|"))
		}
	}()
	gen := 0
	for _, p := range pnrFiles {
		base := sbBody(p, false)
		if rng.Intn(3) == 0 {
			base = pnrCRLF(base)
		}
		r.old[p] = base
		kind := "none"
		if rng.Intn(3) != 0 {
			kind = pnrKinds[rng.Intn(len(pnrKinds))]
		}
		r.now[p] = base
		if kind == "lines" {
			r.now[p] = sbBody(p, true)
		} else if kind != "none" {
			r.now[p] = pnrVariant(base, kind, gen)
		}
		r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
		hist = append(hist, p+"="+kind)
		if kind != "none" && rng.Intn(4) == 0 {
			r.typeInto(p)
			hist = append(hist, "typed "+p)
		}
	}
	r.sess = pnrDoc(t, r.store, r.old, r.now)
	r.doc = r.sess.Doc()
	r.patched = New(r.bufs)
	t.Cleanup(r.patched.Close)
	r.patched.Update(r.doc, r.opts)
	r.check("build")
	for step := 0; step < steps; step++ {
		switch rng.Intn(6) {
		case 0: // a mark, patched
			items := r.doc.Items
			if len(items) == 0 {
				continue
			}
			it := items[rng.Intn(len(items))]
			if err := r.sess.Mark(it.Content); err != nil {
				continue
			}
			doc := r.sess.Doc()
			what := "mark " + it.NewPath
			if rows, tail, ok := doc.Since(r.patched.Current().Doc.Gen()); ok && r.patched.Patch(doc, r.opts, Change{Rows: rows, Tail: tail}) {
				r.taken++
				r.steps = append(r.steps, "T")
				what += " (patched)"
			} else {
				r.refused++
				r.steps = append(r.steps, "R(mark: "+r.patched.Refusal()+")")
				r.patched.Update(doc, r.opts)
			}
			r.doc = doc
			hist = append(hist, what)
			r.check(what)
			continue
		case 1: // a file folded or unfolded
			if len(r.doc.Items) == 0 {
				continue
			}
			title := r.doc.Items[rng.Intn(len(r.doc.Items))].Header.Title
			fo := map[string]bool{}
			for k, v := range r.opts.FoldFiles {
				fo[k] = v
			}
			fo[title] = !fo[title]
			r.opts.FoldFiles = fo
			what := fmt.Sprintf("fold %s=%v", title, fo[title])
			if r.patched.FoldFile(r.opts, title) {
				r.taken++
				r.steps = append(r.steps, "T")
				what += " (patched)"
			} else {
				r.refused++
				r.steps = append(r.steps, "R(fold: "+r.patched.Refusal()+")")
				r.patched.Update(r.doc, r.opts)
			}
			hist = append(hist, what)
			r.check(what)
			continue
		}
		k := 1 + rng.Intn(3)
		var did []string
		for range k {
			p := pnrFiles[rng.Intn(len(pnrFiles))]
			d := r.bufs.docs[p]
			gen++
			lag := rng.Intn(2) == 0 || d.Modified()
			switch op := rng.Intn(9); op {
			case 0:
				r.typeInto(p)
				did = append(did, "type "+p)
			case 1:
				if r.now[p] == "\x00gone" {
					continue
				}
				r.now[p] = d.Buf.Snapshot().Text().String()
				r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
				did = append(did, "save "+p)
			case 2:
				r.now[p] = sbBody(p, true) + fmt.Sprintf("// w%d\n", gen)
				if !lag {
					r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
				}
				did = append(did, fmt.Sprintf("write %s lag=%v", p, lag))
			case 3:
				if d.Modified() {
					continue
				}
				r.now[p] = r.old[p]
				r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
				did = append(did, "revert "+p)
			case 4, 5, 6, 7:
				kind := pnrKinds[op-4]
				r.now[p] = pnrVariant(r.old[p], kind, gen)
				if !lag {
					r.bufs.docs[p] = view.NewDocument(r.now[p], buffer.Options{})
				}
				did = append(did, fmt.Sprintf("%s %s lag=%v", kind, p, lag))
			case 8:
				r.now[p] = "\x00gone"
				did = append(did, "delete "+p)
			}
		}
		h := "[" + strings.Join(did, ", ") + "]"
		hist = append(hist, h)
		r.reloadNow(h)
	}
}

func TestZZPastCapNotOkRevWalk(t *testing.T) {
	n := pnrSeeds
	if n == 0 {
		n = 150
	}
	for seed := int64(pnrFrom); seed < pnrFrom+n; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { pnrWalk(t, seed, 8) })
	}
}

var (
	pnrSeeds, _ = strconv.ParseInt(os.Getenv("PNR_SEEDS"), 10, 64)
	pnrFrom, _  = strconv.ParseInt(os.Getenv("PNR_FROM"), 10, 64)
)
