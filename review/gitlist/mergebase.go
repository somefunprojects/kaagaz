package gitlist

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
)

// defaultBaseTimeout caps each git subprocess in DefaultBase when the caller
// does not specify a timeout (single-ref lookups + git merge-base take ~35 ms
// even on 9,000 refs; a 5 s cap ensures stuck FIFOs or damaged stores fail
// promptly under R104).
const defaultBaseTimeout = 5 * time.Second

// BaseKind says how ResolveBase chose the review's base commit.
type BaseKind uint8

const (
	// BaseHost: explicit host-supplied Options.Base or standalone -base.
	BaseHost BaseKind = iota + 1
	// BaseMergeBase: merge base of HEAD and DefaultBranch (or @{upstream} when on DefaultBranch).
	BaseMergeBase
	// BaseSessionStart: HEAD as pinned at session start (on DefaultBranch with no upstream).
	BaseSessionStart
	// BaseOnDefault: HEAD is on the default branch with no upstream and no SessionHead given.
	BaseOnDefault
	// BaseNoDefault: no default branch was found; using HEAD.
	BaseNoDefault
	// BaseNoCommonHistory: HEAD shares no common commit with DefaultBranch; using HEAD.
	BaseNoCommonHistory
	// BaseShallow: repository is a shallow clone so merge base is unknown; using HEAD.
	BaseShallow
	// BaseUnborn: repository has no commits yet; ID is the empty tree.
	BaseUnborn
)

// IsSessionPin reports whether k resolved via the session-start pin fallback
// (already using SessionHead, or falling back to HEAD on the default branch
// with no upstream or when no default branch exists).
func (k BaseKind) IsSessionPin() bool {
	return k == BaseSessionStart || k == BaseOnDefault || k == BaseNoDefault
}

// ResolveBaseRequest carries the inputs to the single base-selection rule (R25a):
// Options.Base (HostBase) > merge base with the default branch when HEAD is not on
// the default branch or has an upstream > HEAD pinned at session start (SessionHead).
type ResolveBaseRequest struct {
	HostBase    string
	SessionHead string
}

// DefaultBaseResult is the review base computed by DefaultBase.
type DefaultBaseResult struct {
	// ID is the full 40- or 64-hex commit SHA (or the empty tree SHA when Kind == BaseUnborn).
	ID string
	// Kind says why ID was chosen.
	Kind BaseKind
	// DefaultBranch is the short name of the default branch (e.g. "main", "master"),
	// or "" for BaseNoDefault and BaseUnborn.
	DefaultBranch string
	// DefaultRef is the full ref the base was measured against: the one resolved
	// for DefaultBranch (e.g. "refs/remotes/origin/main"), or HEAD's upstream.
	DefaultRef string
	// HeadBranch is HEAD's short branch name when attached, or "" when detached.
	HeadBranch string
}

// Spec returns the review header's short description of how ID was chosen.
// Examples:
//
//	"merge base with origin/main"
//	"session start"
//	"HEAD, on main"
//	"HEAD, no default branch"
//	"HEAD, no common history with main"
//	"Shallow clone: merge base unknown, base is HEAD"
//	"HEAD, no commits yet"
func (r DefaultBaseResult) Spec() string {
	switch r.Kind {
	case BaseHost:
		return r.ID
	case BaseMergeBase:
		return "merge base with " + r.refName()
	case BaseSessionStart:
		return "session start"
	case BaseOnDefault:
		return "HEAD, on " + r.DefaultBranch
	case BaseNoDefault:
		return "HEAD, no default branch"
	case BaseNoCommonHistory:
		return "HEAD, no common history with " + r.refName()
	case BaseShallow:
		return "Shallow clone: merge base unknown, base is HEAD"
	case BaseUnborn:
		return "HEAD, no commits yet"
	}
	return "HEAD"
}

// ResolveBase applies the single review base-selection rule (R25a) under R104's
// guards (no shell, hard timeout, -c core.fsmonitor=false, no optional locks,
// no network):
//
//	Options.Base (host) > merge base with default branch (when HEAD is not on
//	the default branch, or the branch has an upstream) > SessionHead (HEAD at
//	session start).
func ResolveBase(ctx context.Context, root string, req ResolveBaseRequest, opt Options) (DefaultBaseResult, error) {
	if req.HostBase != "" {
		return DefaultBaseResult{ID: req.HostBase, Kind: BaseHost}, nil
	}
	if opt.Timeout <= 0 {
		opt.Timeout = defaultBaseTimeout
	}
	if opt.MaxOutput <= 0 {
		opt.MaxOutput = DefaultMaxOutput
	}
	git := opt.Git
	if git == "" {
		p, err := exec.LookPath("git")
		if err != nil {
			return DefaultBaseResult{}, &Error{Kind: NoGit, Detail: "not on PATH", err: err}
		}
		git = p
	}
	r := runner{git: git, dir: root, env: gitEnv(), timeout: opt.Timeout, maxOut: opt.MaxOutput, started: opt.started}
	if _, err := checkVersion(ctx, &r); err != nil {
		return DefaultBaseResult{}, err
	}
	return resolveBase(ctx, &r, req)
}

// DefaultBase computes the default review base for the git repository holding root
// with no host-supplied base or session-start pin.
func DefaultBase(ctx context.Context, root string, opt Options) (DefaultBaseResult, error) {
	return ResolveBase(ctx, root, ResolveBaseRequest{}, opt)
}

// ResolveBase computes the review base for l's repository using l's guarded runner.
func (l *Lister) ResolveBase(ctx context.Context, req ResolveBaseRequest) (DefaultBaseResult, error) {
	if req.HostBase != "" {
		return DefaultBaseResult{ID: req.HostBase, Kind: BaseHost}, nil
	}
	if l.blobs.isClosed() {
		return DefaultBaseResult{}, &Error{Kind: Closed}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(l.closed, cancel)()
	r := l.r
	if r.timeout <= 0 || r.timeout > defaultBaseTimeout {
		r.timeout = defaultBaseTimeout
	}
	res, err := resolveBase(ctx, &r, req)
	if l.closed.Err() != nil {
		return DefaultBaseResult{}, &Error{Kind: Closed, err: err}
	}
	return res, err
}

// DefaultBase computes the default review base for l's repository using l's guarded runner.
func (l *Lister) DefaultBase(ctx context.Context) (DefaultBaseResult, error) {
	return l.ResolveBase(ctx, ResolveBaseRequest{})
}

func resolveBase(ctx context.Context, r *runner, req ResolveBaseRequest) (DefaultBaseResult, error) {
	if req.HostBase != "" {
		return DefaultBaseResult{ID: req.HostBase, Kind: BaseHost}, nil
	}
	// Phase 1: read HEAD's commit, HEAD's symref, and origin/HEAD's symref in parallel.
	var (
		headID, headRef, originHead string
		headErr, symErr, origErr    error
		wg                          sync.WaitGroup
	)
	run := func(name string, dst *string, dstErr *error, c call) {
		wg.Add(1)
		safego.Go("gitlist "+name, func(_ string, p any, _ []byte) {
			*dstErr = &Error{Kind: Failed, Call: name, Exit: -1, Stderr: "internal error: " + display.SafeLine(anyString(p))}
			wg.Done()
		}, func() {
			*dst, *dstErr = runOneLine(ctx, r, c)
			wg.Done()
		})
	}
	run("rev-parse HEAD", &headID, &headErr, call{
		name:   "git rev-parse",
		okExit: []int{1, 128},
		args:   []string{"rev-parse", "--verify", "--quiet", "HEAD^{commit}"},
	})
	run("symbolic-ref HEAD", &headRef, &symErr, call{
		name:   "git symbolic-ref",
		okExit: []int{1, 128},
		args:   []string{"symbolic-ref", "--quiet", "HEAD"},
	})
	run("symbolic-ref origin/HEAD", &originHead, &origErr, call{
		name:   "git symbolic-ref",
		okExit: []int{1, 128},
		args:   []string{"symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"},
	})
	wg.Wait()

	for _, err := range []error{headErr, symErr, origErr} {
		if err != nil {
			return DefaultBaseResult{}, err
		}
	}

	headBranch := ""
	if s, ok := strings.CutPrefix(headRef, "refs/heads/"); ok {
		headBranch = s
	}

	if headID == "" {
		return resolveUnbornDefaultBase(ctx, r, headRef, headBranch)
	}
	if !isOID(headID) {
		return DefaultBaseResult{}, &Error{Kind: BadOutput, Call: "git rev-parse", Detail: "not an object id"}
	}

	candidates := defaultBranchCandidates(originHead)
	for i, cand := range candidates {
		branch := shortBranchName(cand)
		if headRef != "" && headRef == "refs/heads/"+branch {
			// HEAD is on a local branch with the same name as this candidate.
			// Verify the candidate ref actually resolves to a commit before accepting it
			// (e.g. a dangling origin/HEAD must fall through to the next candidate).
			if cand != headRef {
				got, err := runOneLine(ctx, r, call{
					name:   "git rev-parse",
					okExit: []int{1, 128},
					args:   []string{"rev-parse", "--verify", "--quiet", "--end-of-options", cand + "^{commit}"},
				})
				if err != nil {
					return DefaultBaseResult{}, err
				}
				if !isOID(got) {
					continue
				}
			}
			// On the default branch: if the branch has an upstream, compute the merge base
			// against @{upstream}; otherwise use session-start HEAD (or current HEAD).
			upstreamID, err := runOneLine(ctx, r, call{
				name:   "git rev-parse",
				okExit: []int{1, 128},
				args:   []string{"rev-parse", "--verify", "--quiet", "@{upstream}^{commit}"},
			})
			if err != nil {
				return DefaultBaseResult{}, err
			}
			if isOID(upstreamID) {
				// name the upstream as it is (refs/remotes/upstream/main), not as cand
				up, err := runOneLine(ctx, r, call{
					name:   "git rev-parse",
					okExit: []int{1, 128},
					args:   []string{"rev-parse", "--verify", "--quiet", "--symbolic-full-name", "@{upstream}"},
				})
				if err != nil {
					return DefaultBaseResult{}, err
				}
				if strings.HasPrefix(up, "refs/") {
					cand = up
				}
				return mergeBaseOrFallback(ctx, r, headID, upstreamID, branch, cand, headBranch)
			}
			if req.SessionHead != "" {
				return DefaultBaseResult{
					ID:            req.SessionHead,
					Kind:          BaseSessionStart,
					DefaultBranch: branch,
					DefaultRef:    cand,
					HeadBranch:    headBranch,
				}, nil
			}
			return DefaultBaseResult{
				ID:            headID,
				Kind:          BaseOnDefault,
				DefaultBranch: branch,
				DefaultRef:    cand,
				HeadBranch:    headBranch,
			}, nil
		}

		// Compute merge base between HEAD and cand^{commit}.
		// Exit 0 => common ancestor found.
		// Exit 1 => both commits exist, no common history (or shallow clone).
		// Exit 128 => cand does not exist or is not a commit; fall through.
		mb, err := runOneLine(ctx, r, call{
			name: "git merge-base",
			args: []string{"merge-base", headID, cand + "^{commit}"},
		})
		if err == nil {
			if !isOID(mb) {
				return DefaultBaseResult{}, &Error{Kind: BadOutput, Call: "git merge-base", Detail: "not an object id"}
			}
			if near, ref, err := nearestBase(ctx, r, headID, headRef, mb, candidates[i+1:]); err != nil {
				return DefaultBaseResult{}, err
			} else if ref != "" {
				mb, cand, branch = near, ref, shortBranchName(ref) // R25a as amended
			}
			return DefaultBaseResult{
				ID:            mb,
				Kind:          BaseMergeBase,
				DefaultBranch: branch,
				DefaultRef:    cand,
				HeadBranch:    headBranch,
			}, nil
		}
		var ge *Error
		if errors.As(err, &ge) && ge.Kind == Failed {
			switch ge.Exit {
			case 1:
				return noCommonOrShallow(ctx, r, headID, branch, cand, headBranch)
			case 128:
				continue
			}
		}
		return DefaultBaseResult{}, err
	}

	if req.SessionHead != "" {
		return DefaultBaseResult{
			ID:         req.SessionHead,
			Kind:       BaseSessionStart,
			HeadBranch: headBranch,
		}, nil
	}
	return DefaultBaseResult{
		ID:         headID,
		Kind:       BaseNoDefault,
		HeadBranch: headBranch,
	}, nil
}

// nearestBase applies R25a as amended: of mb (HEAD's merge base with first)
// and HEAD's merge bases with the later candidates that name commits, the one
// that descends from all the others. One merge-base over them together has
// exactly one answer then, named by the first candidate holding it. ref is ""
// when it is mb, when no later candidate is a commit, or when they diverged
// (more than one answer): first stays.
//
// A candidate named like HEAD's own branch is left out, so HEAD on main with
// origin/HEAD naming origin/develop is reviewed against origin/develop's
// merge base, not origin/main's, as before this rule.
func nearestBase(ctx context.Context, r *runner, headID, headRef, mb string, rest []string) (id, ref string, err error) {
	defer func() {
		if err != nil && ctx.Err() == nil { // a refinement: on any failure but a cancel, first stays
			id, ref, err = "", "", nil
		}
	}()
	var cands []string
	var in strings.Builder
	for _, c := range rest {
		if headRef != "refs/heads/"+shortBranchName(c) {
			cands = append(cands, c)
			in.WriteString(c + "\n") // exact: a missing ref reads "<ref> missing"
		}
	}
	// one line per ref (none for none); no ^{commit}, whose peel costs more than the lookup
	lines, err := runLines(ctx, r, call{name: "git cat-file", args: []string{"cat-file", "--batch-check=%(objecttype) %(objectname)"}, stdin: []byte(in.String())})
	if err != nil || len(lines) != len(cands) {
		return "", "", err
	}
	mbArgs := []string{"merge-base", "--all", headID, mb}
	var others []string
	for i, l := range lines {
		if id, ok := strings.CutPrefix(l, "commit "); ok && isOID(id) { // a tag, tree or blob is left out
			others, mbArgs = append(others, cands[i]), append(mbArgs, id)
		}
	}
	if len(others) == 0 {
		return "", "", nil
	}
	out, err := runLines(ctx, r, call{name: "git merge-base", args: mbArgs})
	if err != nil || len(out) != 1 || out[0] == mb || !isOID(out[0]) {
		return "", "", err
	}
	if len(others) == 1 { // not mb, so not below mb: the other's
		return out[0], others[0], nil
	}
	// others are refs that exist, so no ref sits below one: the output is bounded
	holds, err := runLines(ctx, r, call{name: "git for-each-ref", args: append([]string{"for-each-ref", "--format=%(refname)", "--contains", out[0]}, others...)})
	for _, c := range others {
		if err == nil && slices.Contains(holds, c) {
			return out[0], c, nil
		}
	}
	return "", "", err
}

func mergeBaseOrFallback(ctx context.Context, r *runner, headID, targetID, branch, cand, headBranch string) (DefaultBaseResult, error) {
	mb, err := runOneLine(ctx, r, call{
		name: "git merge-base",
		args: []string{"merge-base", headID, targetID},
	})
	if err == nil {
		if !isOID(mb) {
			return DefaultBaseResult{}, &Error{Kind: BadOutput, Call: "git merge-base", Detail: "not an object id"}
		}
		return DefaultBaseResult{
			ID:            mb,
			Kind:          BaseMergeBase,
			DefaultBranch: branch,
			DefaultRef:    cand,
			HeadBranch:    headBranch,
		}, nil
	}
	var ge *Error
	if errors.As(err, &ge) && ge.Kind == Failed && ge.Exit == 1 {
		return noCommonOrShallow(ctx, r, headID, branch, cand, headBranch)
	}
	return DefaultBaseResult{}, err
}

func noCommonOrShallow(ctx context.Context, r *runner, headID, branch, cand, headBranch string) (DefaultBaseResult, error) {
	shallow, err := runOneLine(ctx, r, call{
		name:   "git rev-parse",
		okExit: []int{1, 128},
		args:   []string{"rev-parse", "--is-shallow-repository"},
	})
	if err == nil && shallow == "true" {
		return DefaultBaseResult{
			ID:            headID,
			Kind:          BaseShallow,
			DefaultBranch: branch,
			DefaultRef:    cand,
			HeadBranch:    headBranch,
		}, nil
	}
	return DefaultBaseResult{
		ID:            headID,
		Kind:          BaseNoCommonHistory,
		DefaultBranch: branch,
		DefaultRef:    cand,
		HeadBranch:    headBranch,
	}, nil
}

func resolveUnbornDefaultBase(ctx context.Context, r *runner, headRef, headBranch string) (DefaultBaseResult, error) {
	if _, err := revParseLine(ctx, r, "--git-common-dir"); err != nil {
		return DefaultBaseResult{}, err
	}
	if headRef == "" || !strings.HasPrefix(headRef, "refs/") {
		return DefaultBaseResult{}, &Error{Kind: BadBase, Detail: "HEAD"}
	}
	// Existing HEAD reflog means the repository already had commits and is never unborn.
	_, err := r.run(ctx, call{
		name: "git reflog",
		args: []string{"reflog", "exists", "HEAD"},
	}, func(t *tokens) error {
		_, err := readAllCapped(t, 64<<10)
		return err
	})
	if err == nil {
		return DefaultBaseResult{}, &Error{Kind: BadBase, Detail: "HEAD"}
	}
	var ge *Error
	if !errors.As(err, &ge) || ge.Kind != Failed || ge.Exit != 1 || ge.Stderr != "" {
		return DefaultBaseResult{}, err
	}
	// Confirm headRef is cleanly missing (not corrupt, unreadable, or pointing to a non-commit).
	var out []byte
	res, err := r.run(ctx, call{
		name:   "git rev-parse",
		okExit: []int{1},
		args:   []string{"rev-parse", "--verify", "--quiet", "--end-of-options", headRef},
	}, func(t *tokens) error {
		b, err := readAllCapped(t, 64<<10)
		out = b
		return err
	})
	if err != nil {
		return DefaultBaseResult{}, err
	}
	if len(out) > 0 || len(res.stderr) > 0 {
		return DefaultBaseResult{}, &Error{Kind: BadBase, Detail: "HEAD"}
	}
	// Check whether any ref exists in the repository (stops after 1 ref).
	// An orphan branch in a repository that already has commits is not unborn.
	anyRef, err := runOneLine(ctx, r, call{
		name: "git for-each-ref",
		args: []string{"for-each-ref", "--count=1", "--format=%(refname)"},
	})
	if err != nil {
		return DefaultBaseResult{}, err
	}
	if anyRef != "" {
		return DefaultBaseResult{}, &Error{Kind: BadBase, Detail: "HEAD names an orphan branch with no commits"}
	}
	empty, err := runOneLine(ctx, r, call{
		name:  "git hash-object",
		args:  []string{"hash-object", "-t", "tree", "--stdin"},
		stdin: []byte{},
	})
	if err != nil {
		return DefaultBaseResult{}, err
	}
	if !isOID(empty) {
		return DefaultBaseResult{}, &Error{Kind: BadOutput, Call: "git hash-object", Detail: "not an object id"}
	}
	return DefaultBaseResult{
		ID:         empty,
		Kind:       BaseUnborn,
		HeadBranch: headBranch,
	}, nil
}

func defaultBranchCandidates(originHead string) []string {
	defaults := []string{
		"refs/remotes/origin/main",
		"refs/remotes/origin/master",
		"refs/heads/main",
		"refs/heads/master",
	}
	out := make([]string, 0, len(defaults)+1)
	if strings.HasPrefix(originHead, "refs/") && originHead != "refs/remotes/origin/HEAD" {
		out = append(out, originHead)
	}
	for _, ref := range defaults {
		dup := false
		for _, prev := range out {
			if prev == ref {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, ref)
		}
	}
	return out
}

func shortBranchName(ref string) string {
	if s, ok := strings.CutPrefix(ref, "refs/remotes/origin/"); ok {
		return s
	}
	if s, ok := strings.CutPrefix(ref, "refs/remotes/"); ok {
		if _, rest, ok := strings.Cut(s, "/"); ok {
			return rest
		}
		return s
	}
	if s, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		return s
	}
	return ref
}

// refName is DefaultRef as the header names it: "origin/main",
// "upstream/main", "origin/feature/x" for remote branches, "main" for a
// local one (DefaultBranch when no ref is known).
func (r DefaultBaseResult) refName() string {
	ref := r.DefaultRef
	if ref == "" {
		return r.DefaultBranch
	}
	if s, ok := strings.CutPrefix(ref, "refs/remotes/"); ok {
		return s
	}
	if s, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		return s
	}
	return ref
}

// runLines is c's output lines, empty ones left out.
func runLines(ctx context.Context, r *runner, c call) ([]string, error) {
	var out []byte
	_, err := r.run(ctx, c, func(t *tokens) (err error) { out, err = readAllCapped(t, 64<<10); return })
	return slices.DeleteFunc(strings.Split(string(out), "\n"), func(s string) bool { return s == "" }), err
}

func runOneLine(ctx context.Context, r *runner, c call) (string, error) {
	var out []byte
	_, err := r.run(ctx, c, func(t *tokens) error {
		b, err := readAllCapped(t, 64<<10)
		out = b
		return err
	})
	if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(string(out), "\n")
	return line, nil
}
