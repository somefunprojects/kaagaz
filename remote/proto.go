package remote

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gitlist"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/view/filestore"
	"github.com/somefunprojects/kaagaz/wire"
)

// Wire RPC operation and event names for the remote file, index, review, and control services.
const (
	OpFSRead            = "fs.read"
	OpFSStat            = "fs.stat"
	OpFSReplace         = "fs.replace"
	OpFSRemoveLeftovers = "fs.remove_leftovers"
	OpFSList            = "fs.list"
	OpFSSubscribe       = "fs.subscribe"
	OpFSUnsubscribe     = "fs.unsubscribe"

	OpIndexPaths   = "index.paths"
	OpIndexSearch  = "index.search"
	OpIndexSymbols = "index.symbols"

	OpReviewLoad  = "review.load"
	OpReviewMoved = "review.moved"
	OpReviewHead  = "review.head"
	OpGitBlame    = "git.blame"
	OpReviewBase  = "review.base"

	OpCtrlShow    = "ctrl.show"
	OpCtrlResolve = "ctrl.resolve"
	OpCtrlComment = "ctrl.comment"

	OpLookupRefs    = "lookup.refs"
	OpLookupDef     = "lookup.def"
	OpLookupAt      = "lookup.at"
	OpLookupRename  = "lookup.rename"
	OpLookupSetMode = "lookup.set_mode"
	OpLookupStop    = "lookup.stop"
	OpLookupStatus  = "lookup.status"
	OpLookupUnsaved = "lookup.unsaved"

	EvFSNote       = "fs.note"
	EvLookupStatus = "lookup.status"
)

// Lookup mode names carried on the wire for OpLookupSetMode.
const (
	LookupModeGopls = "gopls"
	LookupModeIndex = "index"
	LookupModeOff   = "off"
)

// Lookup kind names carried on the wire for OpLookupAt.
const (
	LookupKindDef  = "def"
	LookupKindRefs = "refs"
	LookupKindImpl = "impl"
)

// MaxOverlayBytes caps the size of a single unsaved buffer text sent inline in
// a lookup overlay; larger buffers set DirtyOverlay.Large = true with empty Text.
const MaxOverlayBytes = 2 << 20

// BulkThreshold is the payload size above which file content is streamed via
// wire.Peer bulk DATA/END frames rather than carried inline in JSON.
const BulkThreshold = 64 << 10

// InlineByteLimit returns the maximum raw byte-slice length whose JSON base64
// encoding fits within both BulkThreshold and maxFrame minus headroom. Returns
// 0 when no non-empty inline payload fits.
func InlineByteLimit(maxFrame, headroom int) int {
	if maxFrame <= 0 {
		maxFrame = wire.MaxFrame
	}
	avail := maxFrame - headroom
	if avail <= 0 {
		return 0
	}
	lim := (avail / 4) * 3
	if lim > BulkThreshold {
		lim = BulkThreshold
	}
	return lim
}

// DirEntry is one entry returned by remote directory listing.
type DirEntry struct {
	Name    string `json:"name"`
	Dir     bool   `json:"dir"`
	Symlink bool   `json:"symlink,omitempty"`
}

// PathReq carries a workspace-relative (or root-confined) POSIX path.
type PathReq struct {
	Path string `json:"path"`
}

// ReadResp is the RPC response for fs.read.
type ReadResp struct {
	Identity WireIdentity `json:"identity"`
	Data     []byte       `json:"data,omitempty"`
	Bulk     bool         `json:"bulk,omitempty"`
	FSErr    *WireFSError `json:"fs_err,omitempty"`
}

// StatResp is the RPC response for fs.stat.
type StatResp struct {
	Identity WireIdentity `json:"identity"`
	FSErr    *WireFSError `json:"fs_err,omitempty"`
}

// ReplaceReq is the RPC request for fs.replace.
type ReplaceReq struct {
	Path   string      `json:"path"`
	Expect WireExpect  `json:"expect"`
	New    string      `json:"new"` // hex SHA-256
	Opt    WireOptions `json:"opt,omitempty"`
	Data   []byte      `json:"data,omitempty"` // inline when <= BulkThreshold
	Bulk   bool        `json:"bulk,omitempty"` // true when streamed via CallBulkOut
}

// ReplaceResp is the RPC response for fs.replace.
type ReplaceResp struct {
	Result WireResult   `json:"result,omitempty"`
	FSErr  *WireFSError `json:"fs_err,omitempty"`
}

// RemoveLeftoversResp is the RPC response for fs.remove_leftovers.
type RemoveLeftoversResp struct {
	FSErr *WireFSError `json:"fs_err,omitempty"`
}

// ListResp is the RPC response for fs.list.
type ListResp struct {
	Entries []DirEntry   `json:"entries,omitempty"`
	Bulk    bool         `json:"bulk,omitempty"`
	FSErr   *WireFSError `json:"fs_err,omitempty"`
}

// SubscribeReq is the RPC request for fs.subscribe.
type SubscribeReq struct {
	Path string `json:"path"`
}

// SubscribeResp is the RPC response for fs.subscribe.
type SubscribeResp struct{}

// UnsubscribeReq is the RPC request for fs.unsubscribe.
type UnsubscribeReq struct {
	Path string `json:"path"`
}

// UnsubscribeResp is the RPC response for fs.unsubscribe.
type UnsubscribeResp struct{}

// FSNoteEvent is the payload of an EvFSNote notification from server to client.
type FSNoteEvent struct {
	Path     string       `json:"path"`
	Identity WireIdentity `json:"identity"`
}

// PathsReq is the RPC request for index.paths.
type PathsReq struct {
	Fresh bool `json:"fresh,omitempty"`
}

// PathsResp is the RPC response for index.paths.
type PathsResp struct {
	Paths     []string `json:"paths,omitempty"`
	Unchanged bool     `json:"unchanged,omitempty"`
	Short     string   `json:"short,omitempty"`
}

// SymbolsReq is the RPC request for index.symbols.
type SymbolsReq struct {
	Query string `json:"query,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

// WireSymbol is one Go declaration carried over index.symbols.
type WireSymbol struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Container string `json:"container,omitempty"`
	Pkg       string `json:"pkg,omitempty"`
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Col       int    `json:"col,omitempty"`
	Test      bool   `json:"test,omitempty"`
}

// SymbolsResp is the RPC response for index.symbols.
type SymbolsResp struct {
	Symbols   []WireSymbol `json:"symbols,omitempty"`
	Total     int          `json:"total,omitempty"`
	Truncated bool         `json:"truncated,omitempty"`
	Changed   bool         `json:"changed,omitempty"`
	Short     string       `json:"short,omitempty"`
	Notes     []string     `json:"notes,omitempty"`
}

// ListShortError is returned with a partial path list when a folder walk
// was cut by a cap (the caller may still display the returned paths).
type ListShortError struct {
	Why string
}

func (e *ListShortError) Error() string { return e.Why }

// ReviewLoadReq is the RPC request for review.load.
type ReviewLoadReq struct {
	Base        string `json:"base,omitempty"`
	SessionHead string `json:"session_head,omitempty"`
	DeadlineMs  int64  `json:"deadline_ms,omitempty"`
}

// ReviewLoadResp is the RPC response for review.load.
// Small payloads travel inline in Inline; payloads larger than BulkThreshold
// (or the peer's negotiated MaxFrame) stream over wire.Peer bulk DATA frames
// with Bulk == true.
type ReviewLoadResp struct {
	ReviewID string          `json:"review_id"`
	Inline   json.RawMessage `json:"inline,omitempty"`
	Bulk     bool            `json:"bulk,omitempty"`
	SHA256   string          `json:"sha256,omitempty"`
}

// ReviewMovedReq is the RPC request for review.moved.
type ReviewMovedReq struct {
	ReviewID string `json:"review_id"`
}

// ReviewMovedResp is the RPC response for review.moved.
type ReviewMovedResp struct {
	Moved string `json:"moved,omitempty"`
}

// ReviewHeadResp is the RPC response for review.head.
type ReviewHeadResp struct {
	Head    string `json:"head,omitempty"`
	Spec    string `json:"spec,omitempty"`
	NotRepo bool   `json:"not_repo,omitempty"`
	Err     string `json:"err,omitempty"`
}

// GitBlameReq is the RPC request for git.blame (whole-file blame at HEAD on
// the machine holding the files).
type GitBlameReq struct {
	Path     string `json:"path"`
	MaxBytes int64  `json:"max_bytes,omitempty"`
	WantText bool   `json:"want_text,omitempty"`
	PrevHead string `json:"prev_head,omitempty"`
	PrevBlob string `json:"prev_blob,omitempty"`
}

// GitBlameResp carries a JSON-encoded gitlist.Blame inline or over bulk frames.
type GitBlameResp struct {
	Inline json.RawMessage `json:"inline,omitempty"`
	Bulk   bool            `json:"bulk,omitempty"`
	SHA256 string          `json:"sha256,omitempty"`
}

// ReviewBaseReq is the RPC request for review.base.
type ReviewBaseReq struct {
	SessionHead string `json:"session_head,omitempty"`
}

// ReviewBaseResp is the RPC response for review.base.
type ReviewBaseResp struct {
	Base    string           `json:"base,omitempty"`
	Spec    string           `json:"spec,omitempty"`
	Kind    gitlist.BaseKind `json:"kind,omitempty"`
	NotRepo bool             `json:"not_repo,omitempty"`
	Err     string           `json:"err,omitempty"`
}

// ReviewPayload is the JSON body (inline or bulk) of a review.load response.
// Review marks never cross the wire (C13).
type ReviewPayload struct {
	ChangeSet *changeset.ChangeSet `json:"change_set"`
	Facts     *wsfacts.Facts       `json:"facts,omitempty"`
	// Tracked lists the paths in ChangeSet.Files that Facts.Tracked reported
	// as tracked when Facts.IndexKnown is true (Facts.index is unexported).
	Tracked []string `json:"tracked,omitempty"`
	// BaseKind records how the server resolved the review base (R25a).
	BaseKind gitlist.BaseKind `json:"base_kind,omitempty"`
}

// DirtyOverlay carries one unsaved client buffer to the remote server before a
// lookup query. When Large is true, Text is empty so the server records
// NoteUnfed without transferring huge buffers.
type DirtyOverlay struct {
	Path  string `json:"path"`
	Rev   int64  `json:"rev"`
	Text  string `json:"text,omitempty"`
	Large bool   `json:"large,omitempty"`
}

// LookupUnsavedResp is the response for the reverse RPC OpLookupUnsaved. Has
// says the client has a source of unsaved buffers at all (and lookups are not
// off): without it, or from an older client that never sets it, what is
// unsaved is not known, which is not the same as nothing unsaved.
type LookupUnsavedResp struct {
	Overlays []DirtyOverlay `json:"overlays,omitempty"`
	Omitted  int            `json:"omitted,omitempty"`
	Has      bool           `json:"has,omitempty"`
}

// LookupAtReq is the RPC request for lookup.at (def/refs/impl at a buffer position).
type LookupAtReq struct {
	Kind        string         `json:"kind"` // LookupKindDef, LookupKindRefs, LookupKindImpl
	Path        string         `json:"path"`
	Line        int            `json:"line"`
	Col         int            `json:"col"`
	Name        string         `json:"name,omitempty"`
	Overlays    []DirtyOverlay `json:"overlays,omitempty"`
	HasOverlays bool           `json:"has_overlays,omitempty"`
	Omitted     int            `json:"omitted,omitempty"`
}

// LookupRenameReq is the RPC request for lookup.rename.
type LookupRenameReq struct {
	Path        string         `json:"path"`
	Line        int            `json:"line"`
	Col         int            `json:"col"`
	NewName     string         `json:"new_name"`
	Overlays    []DirtyOverlay `json:"overlays,omitempty"`
	HasOverlays bool           `json:"has_overlays,omitempty"`
	Omitted     int            `json:"omitted,omitempty"`
}

// WireTextEdit is one UTF-8 byte-offset edit carried over lookup.rename.
type WireTextEdit struct {
	Start   int    `json:"start"`
	End     int    `json:"end"`
	NewText string `json:"new_text"`
}

// WireFileEdit is one file's edits carried over lookup.rename.
type WireFileEdit struct {
	Path     string         `json:"path"`
	FromOpen bool           `json:"from_open,omitempty"`
	DiskHash string         `json:"disk_hash,omitempty"`
	FedRev   int64          `json:"fed_rev,omitempty"`
	Edits    []WireTextEdit `json:"edits"`
}

// LookupRenameResp is the RPC response for lookup.rename.
type LookupRenameResp struct {
	Files []WireFileEdit `json:"files,omitempty"`
}

// SearchReq is the RPC request for index.search: a wire.SearchRequest with
// the client's unsaved overlays, as lookup.refs carries them. An older server
// reads only the search fields.
type SearchReq struct {
	wire.SearchRequest
	Overlays    []DirtyOverlay `json:"overlays,omitempty"`
	HasOverlays bool           `json:"has_overlays,omitempty"`
	Omitted     int            `json:"omitted,omitempty"`
}

// LookupSymbolReq is the RPC request for lookup.refs and lookup.def.
type LookupSymbolReq struct {
	Req         wire.SymbolRequest `json:"req"`
	Overlays    []DirtyOverlay     `json:"overlays,omitempty"`
	HasOverlays bool               `json:"has_overlays,omitempty"`
	Omitted     int                `json:"omitted,omitempty"`
}

// LookupHitMeta preserves wire.LookupHit's in-process freshness fields (Disk
// SHA-256 and Fed revision / FedMoved) across the remote wire stream without
// altering wire.LookupHit's json:"-" tags for cmd/dt.
type LookupHitMeta struct {
	Disk string `json:"disk,omitempty"`
	Fed  int64  `json:"fed,omitempty"`
}

// LookupWireResult wraps wire.LookupResult with its in-process freshness fields
// (AskedFed, Outside, and per-hit Disk/Fed) for the remote workspace stream.
type LookupWireResult struct {
	Result     wire.LookupResult `json:"result"`
	AskedFed   *int64            `json:"asked_fed,omitempty"`
	Outside    int               `json:"outside,omitempty"`
	GroupsMeta [][]LookupHitMeta `json:"groups_meta,omitempty"`
}

// FromLookupResult wraps r into a LookupWireResult preserving AskedFed,
// Outside, and every hit's Disk SHA-256 and Fed revision.
func FromLookupResult(r wire.LookupResult) LookupWireResult {
	w := LookupWireResult{
		Result:  r,
		Outside: r.Outside,
	}
	if r.AskedFed != nil {
		v := *r.AskedFed
		w.AskedFed = &v
	}
	hasMeta := false
	meta := make([][]LookupHitMeta, len(r.Groups))
	for gi, g := range r.Groups {
		if len(g.Hits) == 0 {
			continue
		}
		gm := make([]LookupHitMeta, len(g.Hits))
		for hi, h := range g.Hits {
			var m LookupHitMeta
			if h.Disk != ([32]byte{}) {
				m.Disk = hex.EncodeToString(h.Disk[:])
				hasMeta = true
			}
			if h.Fed != 0 {
				m.Fed = h.Fed
				hasMeta = true
			}
			gm[hi] = m
		}
		meta[gi] = gm
	}
	if hasMeta {
		w.GroupsMeta = meta
	}
	return w
}

// ToLookupResult reconstructs wire.LookupResult with AskedFed, Outside, and
// per-hit Disk/Fed restored.
func (w LookupWireResult) ToLookupResult() wire.LookupResult {
	out := w.Result
	out.Outside = w.Outside
	if w.AskedFed != nil {
		v := *w.AskedFed
		out.AskedFed = &v
	} else {
		out.AskedFed = nil
	}
	if len(w.GroupsMeta) > 0 && len(out.Groups) > 0 {
		groups := make([]wire.HitGroup, len(out.Groups))
		copy(groups, out.Groups)
		for gi := range groups {
			if gi >= len(w.GroupsMeta) || len(w.GroupsMeta[gi]) == 0 || len(groups[gi].Hits) == 0 {
				continue
			}
			hits := make([]wire.LookupHit, len(groups[gi].Hits))
			copy(hits, groups[gi].Hits)
			gm := w.GroupsMeta[gi]
			for hi := range hits {
				if hi >= len(gm) {
					break
				}
				if gm[hi].Disk != "" {
					if h, err := DecodeHash(gm[hi].Disk); err == nil {
						hits[hi].Disk = h
					}
				}
				hits[hi].Fed = gm[hi].Fed
			}
			groups[gi].Hits = hits
		}
		out.Groups = groups
	}
	return out
}

// LookupModeReq is the RPC request for lookup.set_mode.
type LookupModeReq struct {
	Mode string `json:"mode"` // LookupModeGopls, LookupModeIndex, LookupModeOff
}

// LookupStatusResp is the RPC response for lookup.status / lookup.set_mode /
// lookup.stop and the payload of EvLookupStatus events.
type LookupStatusResp struct {
	Status string `json:"status"`
}

// WireIdentity is the JSON representation of filestore.Identity.
type WireIdentity struct {
	Exists         bool   `json:"exists,omitempty"`
	Size           int64  `json:"size,omitempty"`
	ModTimeNano    int64  `json:"mtime_ns,omitempty"`
	Mode           uint32 `json:"mode,omitempty"`
	Hash           string `json:"hash,omitempty"`
	Hashed         bool   `json:"hashed,omitempty"`
	Kind           uint8  `json:"kind,omitempty"`
	Dev            uint64 `json:"dev,omitempty"`
	Ino            uint64 `json:"ino,omitempty"`
	ChangeTimeNano int64  `json:"ctime_ns,omitempty"`
	Bits           uint32 `json:"bits,omitempty"`
	UID            uint32 `json:"uid,omitempty"`
	GID            uint32 `json:"gid,omitempty"`
	Flags          uint32 `json:"flags,omitempty"`
	Nlink          uint64 `json:"nlink,omitempty"`
	// Entry: where the name resolved to on the server (filestore.Entry);
	// the server's Local checks it on Replace.
	Entry *WireEntry `json:"entry,omitempty"`
}

// WireEntry is the JSON representation of filestore.Entry.
type WireEntry struct {
	Dev  uint64 `json:"dev"`
	Ino  uint64 `json:"ino"`
	Name string `json:"name"`
	Path string `json:"path"`
}

func fromEntry(e filestore.Entry) *WireEntry {
	if e.IsZero() {
		return nil
	}
	return &WireEntry{Dev: e.Dev, Ino: e.Ino, Name: e.Name, Path: e.Path}
}

func (w *WireEntry) toEntry() filestore.Entry {
	if w == nil {
		return filestore.Entry{}
	}
	return filestore.Entry{Dev: w.Dev, Ino: w.Ino, Name: w.Name, Path: w.Path}
}

// FromIdentity converts a filestore.Identity to WireIdentity.
func FromIdentity(id filestore.Identity) WireIdentity {
	if !id.Exists && !id.Hashed && id.Kind == filestore.Absent {
		return WireIdentity{Entry: fromEntry(id.Entry)}
	}
	w := WireIdentity{
		Exists: id.Exists,
		Size:   id.Size,
		Mode:   uint32(id.Mode),
		Hashed: id.Hashed,
		Kind:   uint8(id.Kind),
		Dev:    id.Dev,
		Ino:    id.Ino,
		Bits:   id.Bits,
		UID:    id.UID,
		GID:    id.GID,
		Flags:  id.Flags,
		Nlink:  id.Nlink,
		Entry:  fromEntry(id.Entry),
	}
	if !id.ModTime.IsZero() {
		w.ModTimeNano = id.ModTime.UnixNano()
	}
	if !id.ChangeTime.IsZero() {
		w.ChangeTimeNano = id.ChangeTime.UnixNano()
	}
	if id.Hashed {
		w.Hash = hex.EncodeToString(id.Hash[:])
	}
	return w
}

// ToIdentity converts a WireIdentity back to filestore.Identity. If Hashed is
// set but Hash is malformed, Hashed is cleared so a zero hash is never treated
// as valid proof of content.
func (w WireIdentity) ToIdentity() filestore.Identity {
	id, err := w.ToIdentityChecked()
	if err != nil {
		id.Hashed = false
		id.Hash = filestore.Hash{}
	}
	return id
}

// ToIdentityChecked converts WireIdentity to filestore.Identity and returns a
// protocol error if Hashed is true but Hash is not a valid 64-character hex
// SHA-256 digest.
func (w WireIdentity) ToIdentityChecked() (filestore.Identity, error) {
	if !w.Exists && !w.Hashed && filestore.Kind(w.Kind) == filestore.Absent {
		return filestore.Identity{Entry: w.Entry.toEntry()}, nil
	}
	id := filestore.Identity{
		Exists: w.Exists,
		Size:   w.Size,
		Mode:   fs.FileMode(w.Mode),
		Hashed: w.Hashed,
		Kind:   filestore.Kind(w.Kind),
		Dev:    w.Dev,
		Ino:    w.Ino,
		Bits:   w.Bits,
		UID:    w.UID,
		GID:    w.GID,
		Flags:  w.Flags,
		Nlink:  w.Nlink,
		Entry:  w.Entry.toEntry(),
	}
	if w.ModTimeNano != 0 || w.Exists {
		id.ModTime = time.Unix(0, w.ModTimeNano)
	}
	if w.ChangeTimeNano != 0 || w.Exists {
		id.ChangeTime = time.Unix(0, w.ChangeTimeNano)
	}
	if w.Hashed {
		h, err := DecodeHash(w.Hash)
		if err != nil {
			id.Hashed = false
			return id, wire.Errorf(wire.CodeProtocol, "malformed sha256 hash in file identity")
		}
		id.Hash = h
	}
	return id, nil
}

// WireExpect is the JSON representation of filestore.Expect.
type WireExpect struct {
	Absent bool       `json:"absent,omitempty"`
	Hash   string     `json:"hash,omitempty"`
	Entry  *WireEntry `json:"entry,omitempty"`
}

// FromExpect converts filestore.Expect to WireExpect.
func FromExpect(e filestore.Expect) WireExpect {
	if e.Absent {
		return WireExpect{Absent: true, Entry: fromEntry(e.Entry)}
	}
	return WireExpect{Hash: hex.EncodeToString(e.Hash[:]), Entry: fromEntry(e.Entry)}
}

// ToExpect converts WireExpect to filestore.Expect.
func (w WireExpect) ToExpect() (filestore.Expect, error) {
	if w.Absent {
		return filestore.Expect{Absent: true, Entry: w.Entry.toEntry()}, nil
	}
	h, err := DecodeHash(w.Hash)
	if err != nil {
		return filestore.Expect{}, err
	}
	return filestore.Expect{Hash: h, Entry: w.Entry.toEntry()}, nil
}

// EncodeHash hex-encodes a filestore.Hash.
func EncodeHash(h filestore.Hash) string {
	return hex.EncodeToString(h[:])
}

// DecodeHash parses a hex-encoded SHA-256 hash.
func DecodeHash(s string) (filestore.Hash, error) {
	var h filestore.Hash
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != sha256.Size {
		return h, wire.Errorf(wire.CodeBadRequest, "invalid sha256 hash")
	}
	copy(h[:], b)
	return h, nil
}

// WireOptions is the JSON representation of filestore.Options.
type WireOptions struct {
	Overwrite bool `json:"overwrite,omitempty"`
}

// FromOptions converts filestore.Options to WireOptions.
func FromOptions(o filestore.Options) WireOptions {
	return WireOptions{Overwrite: o.Overwrite}
}

// ToOptions converts WireOptions to filestore.Options.
func (w WireOptions) ToOptions() filestore.Options {
	return filestore.Options{Overwrite: w.Overwrite}
}

// WireResult is the JSON representation of filestore.Result.
type WireResult struct {
	Now          WireIdentity `json:"now"`
	How          uint8        `json:"how"`
	ChangedSince bool         `json:"changed_since,omitempty"`
	Durable      bool         `json:"durable,omitempty"`
}

// FromResult converts filestore.Result to WireResult.
func FromResult(r filestore.Result) WireResult {
	return WireResult{
		Now:          FromIdentity(r.Now),
		How:          uint8(r.How),
		ChangedSince: r.ChangedSince,
		Durable:      r.Durable,
	}
}

// ToResult converts WireResult to filestore.Result.
func (w WireResult) ToResult() filestore.Result {
	return filestore.Result{
		Now:          w.Now.ToIdentity(),
		How:          filestore.How(w.How),
		ChangedSince: w.ChangedSince,
		Durable:      w.Durable,
	}
}

// WireFSError preserves filestore typed errors across the wire so errors.Is
// and errors.As work identically on the client.
type WireFSError struct {
	Kind    string        `json:"kind"`
	Refused bool          `json:"refused,omitempty"`
	Name    string        `json:"name,omitempty"`
	Now     *WireIdentity `json:"now,omitempty"`
	Note    string        `json:"note,omitempty"`
	Why     string        `json:"why,omitempty"`
	Cause   string        `json:"cause,omitempty"`
	Msg     string        `json:"msg,omitempty"`
}

const (
	fsErrChanged         = "changed"
	fsErrReadOnly        = "read_only"
	fsErrNotRegular      = "not_regular"
	fsErrUnreadable      = "unreadable"
	fsErrNeedsOverwrite  = "needs_overwrite"
	fsErrNoSpace         = "no_space"
	fsErrDamaged         = "damaged"
	fsErrTorn            = "torn"
	fsErrContentMismatch = "content_mismatch"
	fsErrUnknownOutcome  = "unknown_outcome"
	fsErrNoWatch         = "no_watch"
	fsErrOther           = "other"
)

func sentinelToKind(err error) string {
	switch {
	case errors.Is(err, filestore.ErrChanged):
		return fsErrChanged
	case errors.Is(err, filestore.ErrReadOnly):
		return fsErrReadOnly
	case errors.Is(err, filestore.ErrNotRegular):
		return fsErrNotRegular
	case errors.Is(err, filestore.ErrUnreadable):
		return fsErrUnreadable
	case errors.Is(err, filestore.ErrNeedsOverwrite):
		return fsErrNeedsOverwrite
	case errors.Is(err, filestore.ErrNoSpace):
		return fsErrNoSpace
	case errors.Is(err, filestore.ErrDamaged):
		return fsErrDamaged
	case errors.Is(err, filestore.ErrTorn):
		return fsErrTorn
	case errors.Is(err, filestore.ErrContentMismatch):
		return fsErrContentMismatch
	case errors.Is(err, filestore.ErrUnknownOutcome):
		return fsErrUnknownOutcome
	case errors.Is(err, filestore.ErrNoWatch):
		return fsErrNoWatch
	default:
		return fsErrOther
	}
}

func kindToSentinel(kind string) error {
	switch kind {
	case fsErrChanged:
		return filestore.ErrChanged
	case fsErrReadOnly:
		return filestore.ErrReadOnly
	case fsErrNotRegular:
		return filestore.ErrNotRegular
	case fsErrUnreadable:
		return filestore.ErrUnreadable
	case fsErrNeedsOverwrite:
		return filestore.ErrNeedsOverwrite
	case fsErrNoSpace:
		return filestore.ErrNoSpace
	case fsErrDamaged:
		return filestore.ErrDamaged
	case fsErrTorn:
		return filestore.ErrTorn
	case fsErrContentMismatch:
		return filestore.ErrContentMismatch
	case fsErrUnknownOutcome:
		return filestore.ErrUnknownOutcome
	case fsErrNoWatch:
		return filestore.ErrNoWatch
	default:
		return nil
	}
}

// FromFSError converts a filestore error into WireFSError. If err is a
// *wire.Error (such as wire.ErrOutside), it returns (nil, err) so wire.Peer
// delivers it as a wire-level error.
func FromFSError(err error) (*WireFSError, error) {
	if err == nil {
		return nil, nil
	}
	var we *wire.Error
	if errors.As(err, &we) {
		return nil, we
	}
	if errors.Is(err, filestore.ErrOutside) {
		return nil, wire.Errorf(wire.CodeOutside, "%s", err.Error())
	}
	var ce *filestore.ChangedError
	if errors.As(err, &ce) {
		now := FromIdentity(ce.Now)
		return &WireFSError{
			Kind: fsErrChanged,
			Name: ce.Name,
			Now:  &now,
			Note: ce.Note,
		}, nil
	}
	var re *filestore.RefusedError
	if errors.As(err, &re) {
		we := &WireFSError{
			Kind:    sentinelToKind(re.Kind),
			Refused: true,
			Name:    re.Name,
			Why:     re.Why,
		}
		if re.Err != nil {
			we.Cause = re.Err.Error()
		}
		return we, nil
	}
	return &WireFSError{
		Kind: sentinelToKind(err),
		Msg:  err.Error(),
	}, nil
}

// ToError reconstructs the typed filestore error on the client side.
func (e *WireFSError) ToError() error {
	if e == nil {
		return nil
	}
	if e.Kind == fsErrChanged && !e.Refused {
		ce := &filestore.ChangedError{
			Name: e.Name,
			Note: e.Note,
		}
		if e.Now != nil {
			ce.Now = e.Now.ToIdentity()
		}
		return ce
	}
	sentinel := kindToSentinel(e.Kind)
	if e.Refused && sentinel != nil {
		var cause error
		if e.Cause != "" {
			cause = errors.New(e.Cause)
		}
		return &filestore.RefusedError{
			Name: e.Name,
			Kind: sentinel,
			Why:  e.Why,
			Err:  cause,
		}
	}
	if sentinel != nil {
		if e.Msg != "" && e.Msg != sentinel.Error() {
			return fmt.Errorf("%s: %w", e.Msg, sentinel)
		}
		return sentinel
	}
	if e.Msg != "" {
		return errors.New(e.Msg)
	}
	return errors.New("remote filesystem error")
}
