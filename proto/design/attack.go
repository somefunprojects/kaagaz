package main

// Adversarial review of note 14: the same drawing functions, hostile content.
// Nothing here is registered unless -only starts with "atk", so the note's own
// pictures stay reproducible with a plain `go run ./proto/design`.
//
//	go run ./proto/design -only atk -out DIR
//	DESIGN_SCALE=1 go run ./proto/design -only atk-scale -out DIR/1x
//	ATTACK_TABLE=1 go run ./proto/design -only atk-none      (colour-blind distances)

import (
	"flag"
	"fmt"
	"math"
	"os"
	"reflect"
	"strconv"
	"strings"
)

const (
	longDir  = "services/payments/internal/reconciliation/adapters/thirdparty/legacy_gateway_v2/generated/protobuf/messages/"
	longName = "settlement_reconciliation_batch_processor_integration_test.go"
	longSym  = "func (p *SettlementReconciliationBatchProcessor) reconcileOutstandingLedgerEntries"

	heb = "למה חוצץ בגודל 1? כתוב את זה בהערה ליד השורה הזאת, כי הקורא הבא לא יבין."
	ara = "لماذا حجم المخزن المؤقت 1؟ اكتب ذلك في تعليق بجانب هذا السطر."
	cjk = "为什么缓冲区大小是1？请在注释里说明这一行没有空格所以贪心换行无法断开它会一直延伸到边界之外。"
)

// swap runs draw with package variables changed, then puts them back.
func swap(set func() func(), draw func(g *G)) func(g *G) {
	return func(g *G) {
		restore := set()
		defer restore()
		draw(g)
	}
}

func setFile(dir, name, sym string, cs []comment, src string) func() func() {
	return func() func() {
		od, on, os_, oc, osrc := fileDir, fileName, fileSym, fileComments, fileSrc
		if name != "" {
			fileDir, fileName, fileSym = dir, name, sym
		}
		if cs != nil {
			fileComments = cs
		}
		if src != "" {
			fileSrc = src
		}
		return func() { fileDir, fileName, fileSym, fileComments, fileSrc = od, on, os_, oc, osrc }
	}
}

func setReview(dir, name, sym string, rs []string, says, cm string, ls []lane) func() func() {
	return func() func() {
		a, b, c, d, e, f, l := revDir, revName, revSym, revReasons, revSays, revComment, lanes
		if name != "" {
			revDir, revName, revSym = dir, name, sym
		}
		if rs != nil {
			revReasons = rs
		}
		if says != "" {
			revSays = says
		}
		if cm != "" {
			revComment = cm
		}
		if ls != nil {
			lanes = ls
		}
		return func() { revDir, revName, revSym, revReasons, revSays, revComment, lanes = a, b, c, d, e, f, l }
	}
}

// sqrtLanes applies §7.2's rule literally: widths by the square root of each
// lane's count with a floor of 48 px, over a strip of the given width.
func sqrtLanes(ls []lane, stripW float32) []lane {
	out := append([]lane{}, ls...)
	avail := stripW - 3*float32(len(ls)-1)
	// find k so that sum(max(48, k*sqrt(n))) == avail
	lo, hi := float32(0), avail
	for i := 0; i < 60; i++ {
		k := (lo + hi) / 2
		var s float32
		for _, l := range ls {
			s += maxf(48, k*float32(math.Sqrt(float64(l.total))))
		}
		if s > avail {
			hi = k
		} else {
			lo = k
		}
	}
	for i, l := range ls {
		out[i].weight = maxf(48, lo*float32(math.Sqrt(float64(l.total))))
	}
	return out
}

func maxf(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

// longSrc is the mock file with two 300-character lines (152 and 173).
func longSrc() string {
	ls := strings.Split(strings.Trim(srcCall, "\n"), "\n")
	long := "\tc.metrics.Observe(ctx, \"wire.client.call.duration\", time.Since(start), attribute.String(\"op\", op), attribute.Int64(\"id\", int64(id)), attribute.Bool(\"subscribed\", sub != nil), attribute.String(\"peer\", c.l.peer.String()), attribute.Int(\"pending\", len(c.pending)), attribute.Int(\"body_bytes\", len(body)), attribute.String(\"trace\", traceID(ctx)))"
	ls[152-141] = long
	ls[173-141] = long
	return strings.Join(ls, "\n")
}

// cvd simulates a dichromat (Machado, Oliveira and Fernandes 2009, severity 1)
// by transforming every colour of a theme.
func cvd(t *Theme, kind string) *Theme {
	m := map[string][9]float64{
		"deutan": {0.367322, 0.860646, -0.227968, 0.280085, 0.672501, 0.047413, -0.011820, 0.042940, 0.968881},
		"protan": {0.152286, 1.052583, -0.204868, 0.114503, 0.786281, 0.099216, -0.003882, -0.048116, 1.051998},
		"tritan": {1.255528, -0.076749, -0.178779, -0.078411, 0.930809, 0.147602, 0.004733, 0.691367, 0.303900},
	}[kind]
	c := *t
	v := reflect.ValueOf(&c).Elem()
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		if f.Type() == reflect.TypeOf(Color(0)) {
			f.Set(reflect.ValueOf(simColor(Color(f.Uint()), kind, m)))
		}
	}
	return &c
}

func simColor(c Color, kind string, m [9]float64) Color {
	r, g, b := rgb(c)
	r, g, b = lin(r), lin(g), lin(b)
	var o [3]float64
	if kind == "grey" {
		y := 0.2126*r + 0.7152*g + 0.0722*b
		o = [3]float64{y, y, y}
	} else {
		o = [3]float64{m[0]*r + m[1]*g + m[2]*b, m[3]*r + m[4]*g + m[5]*b, m[6]*r + m[7]*g + m[8]*b}
	}
	enc := func(v float64) Color {
		v = math.Max(0, math.Min(1, v))
		if v <= 0.0031308 {
			v *= 12.92
		} else {
			v = 1.055*math.Pow(v, 1/2.4) - 0.055
		}
		return Color(math.Round(v * 255))
	}
	return enc(o[0])<<24 | enc(o[1])<<16 | enc(o[2])<<8 | c&0xff
}

func lab(c Color) (l, a, b float64) {
	r, g, bl := rgb(c)
	r, g, bl = lin(r), lin(g), lin(bl)
	x := (0.4124*r + 0.3576*g + 0.1805*bl) / 0.95047
	y := 0.2126*r + 0.7152*g + 0.0722*bl
	z := (0.0193*r + 0.1192*g + 0.9505*bl) / 1.08883
	f := func(t float64) float64 {
		if t > 0.008856 {
			return math.Cbrt(t)
		}
		return 7.787*t + 16.0/116
	}
	return 116*f(y) - 16, 500 * (f(x) - f(y)), 200 * (f(y) - f(z))
}

func deltaE(p, q Color) float64 {
	l1, a1, b1 := lab(p)
	l2, a2, b2 := lab(q)
	return math.Sqrt((l1-l2)*(l1-l2) + (a1-a2)*(a1-a2) + (b1-b2)*(b1-b2))
}

// cvdTable prints how far apart the five meanings stay (CIE76 delta E; under
// about 10 two 6 px dots or 3 px bars are not reliably told apart).
func cvdTable() {
	for _, base := range []*Theme{darkTheme(), lightTheme()} {
		fmt.Printf("\n%s: delta E between meanings (and L* difference)\n", base.Name)
		fmt.Printf("  %-22s %8s %8s %8s %8s %8s\n", "pair", "normal", "deutan", "protan", "tritan", "grey")
		pairs := []struct {
			n    string
			a, b func(*Theme) Color
		}{
			{"you / agent", func(t *Theme) Color { return t.You }, func(t *Theme) Color { return t.Agent }},
			{"added / removed", func(t *Theme) Color { return t.Add }, func(t *Theme) Color { return t.Del }},
			{"needs / added", func(t *Theme) Color { return t.Needs }, func(t *Theme) Color { return t.Add }},
			{"needs / removed", func(t *Theme) Color { return t.Needs }, func(t *Theme) Color { return t.Del }},
			{"agent / tertiary", func(t *Theme) Color { return t.Agent }, func(t *Theme) Color { return t.Text3 }},
			{"you / tertiary", func(t *Theme) Color { return t.You }, func(t *Theme) Color { return t.Text3 }},
			{"add tint / del tint", func(t *Theme) Color { return t.AddBg }, func(t *Theme) Color { return t.DelBg }},
			{"you wash / canvas", func(t *Theme) Color { return t.YouWash }, func(t *Theme) Color { return t.Bg }},
			{"you wash / row hover", func(t *Theme) Color { return t.YouWash }, func(t *Theme) Color { return t.RowHover }},
			{"add tint / canvas", func(t *Theme) Color { return t.AddBg }, func(t *Theme) Color { return t.Bg }},
			{"del tint / canvas", func(t *Theme) Color { return t.DelBg }, func(t *Theme) Color { return t.Bg }},
			{"panel / canvas", func(t *Theme) Color { return t.Panel }, func(t *Theme) Color { return t.Bg }},
			{"hairline / canvas", func(t *Theme) Color { return t.Hair }, func(t *Theme) Color { return t.Bg }},
			{"kw / typ (syntax)", func(t *Theme) Color { return t.Kw }, func(t *Theme) Color { return t.Typ }},
			{"kw / text (syntax)", func(t *Theme) Color { return t.Kw }, func(t *Theme) Color { return t.Text }},
		}
		for _, p := range pairs {
			fmt.Printf("  %-22s %8.1f", p.n, deltaE(p.a(base), p.b(base)))
			for _, k := range []string{"deutan", "protan", "tritan", "grey"} {
				t := cvd(base, k)
				fmt.Printf(" %8.1f", deltaE(p.a(t), p.b(t)))
			}
			l1, _, _ := lab(p.a(base))
			l2, _, _ := lab(p.b(base))
			fmt.Printf("   dL %.1f   contrast %.2f\n", math.Abs(l1-l2), Contrast(p.a(base), p.b(base)))
		}
	}
}

func registerAttack() {
	only := flag.Lookup("only").Value.String()
	if !strings.HasPrefix(only, "atk") {
		return
	}
	if s := os.Getenv("DESIGN_SCALE"); s != "" {
		if v, err := strconv.ParseFloat(s, 32); err == nil {
			renderScale = float32(v)
		}
	}
	if os.Getenv("ATTACK_TABLE") != "" {
		cvdTable()
	}
	d, l := darkTheme(), lightTheme()

	// ---- 1. long paths and names: header, tray, summon rows, review item header
	longCs := []comment{
		{"client.go", 152, 152, "Why a buffer of 1? Say it in a comment.", cAnswered, "Added: the reader must never block on a caller that already gave up."},
		{longName, 1192, 1192, "Cancel can block too. Same treatment?", cDraft, ""},
		{longName, 71, 75, "Keep write for the handshake only and rename it.", cDraft, ""},
		{"settlement_reconciliation_batch_processor.go", 0, 0, "Test with a reader that never reads.", cDraft, ""},
	}
	for _, w := range []float32{1440, 1100, 720, 320} {
		h := float32(900)
		if w == 320 {
			h = 568
		}
		n := itoa(int(w))
		add("atk-path-file-"+n, w, h, swap(setFile(longDir, longName, longSym, longCs, ""), fileScreen(d, false)))
		add("atk-path-review-"+n, w, h, swap(setReview(longDir, longName, longSym, nil, "", "", nil), reviewScreen(d)))
	}
	add("atk-path-summon", 1440, 900, func(g *G) {
		o := fileRows
		defer func() { fileRows = o }()
		fileRows = []srow{
			{name: "cli_" + longName, dir: longDir, right: "changed after review", dot: 1},
			{name: "client.go", dir: longDir, right: "open"},
			{name: "cli_" + longName, dir: "a/"},
			{name: "客户端_连接_重试_策略.go", dir: "内部/网络/"},
			{name: "عميل_الاتصال.go", dir: "داخلي/شبكة/"},
			{name: "cliptext.go", dir: "view/"},
		}
		summonScreen(d)(g)
	})

	// ---- 2. margin under load
	var many []comment
	for n := 147; n <= 182; n++ {
		st := cSent
		if n%3 == 0 {
			st = cAnswered
		}
		c := comment{"client.go", n, n, fmt.Sprintf("Comment %d of 200: why is this line written this way and not the other?", n-146), st, ""}
		if st == cAnswered {
			c.reply = "Because the reader must never block on a caller that already gave up."
		}
		many = append(many, c)
	}
	many = append(many, comment{"conn.go", 71, 75, "Keep write for the handshake only and rename it.", cDraft, ""})
	add("atk-notes-200-1440", 1440, 900, swap(setFile("", "", "", many, ""), fileScreen(d, false)))
	add("atk-notes-200-720", 720, 900, swap(setFile("", "", "", many, ""), fileScreen(d, false)))
	para := "This lock is held across the write, and I think that is the whole bug, so I want to walk through it slowly. "
	big := []comment{
		{"client.go", 152, 152, strings.Repeat(para, 16), cSent, ""},
		{"client.go", 172, 177, "A stalled stream used to hang here. Is the writer goroutine the only sender now?", cSent, ""},
		{"conn.go", 71, 75, "Keep write for the handshake only and rename it.", cDraft, ""},
	}
	add("atk-note-40lines-1440", 1440, 900, swap(setFile("", "", "", big, ""), fileScreen(d, false)))
	add("atk-note-40lines-720", 720, 900, swap(setFile("", "", "", big, ""), fileScreen(d, false)))

	// ---- 3. the lane strip under the rule as written
	orig := append([]lane{}, lanes...)
	huge := []lane{{"Decisions", 1, 3, 0, 1, false}, {"Logic", 2, 9, 0, 0, false}, {"Tests", 0, 14, 0, 0, false}, {"Mechanical", 41, 5000, 0, 0, true}, {"Opaque", 0, 2, 0, 0, false}}
	for _, w := range []float32{1440, 720, 320} {
		h := float32(300)
		n := itoa(int(w))
		add("atk-strip-asdrawn-sqrt-"+n, w, h, swap(setReview("", "", "", nil, "", "", sqrtLanes(orig, w-2*pad)), reviewScreen(d)))
		add("atk-strip-3-vs-5000-"+n, w, h, swap(setReview("", "", "", nil, "", "", sqrtLanes(huge, w-2*pad)), reviewScreen(d)))
	}
	// current lane is the big one (review tail uses cur = 3)
	add("atk-strip-3-vs-5000-tail", 1440, 300, swap(setReview("", "", "", nil, "", "", sqrtLanes(huge, 1400)), reviewTail(d)))

	// ---- 4. reasons that need three lines; a long agent sentence; a long note
	rs := []string{"!an error path was removed and the error it returned was the only way a caller learned the body was too large",
		"9 callers in this change and 31 more outside it, in cmd/dt, review/reviewdoc and spikes/embed",
		"!no test touches these lines, and the two tests that used to were deleted in this same change",
		"=the lock order is unchanged", "return type changed"}
	says := strings.Repeat("Requests now go through one writer goroutine, so a stalled stream cannot hold a caller past its deadline. ", 5)
	note3 := strings.Repeat("The too-large check is gone. Where does a 2 MB body fail now? ", 6)
	for _, w := range []float32{1440, 720, 320} {
		h := float32(900)
		if w == 320 {
			h = 568
		}
		add("atk-reasons-"+itoa(int(w)), w, h, swap(setReview("", "", "", rs, says, note3, nil), reviewScreen(d)))
	}

	// ---- 5. right-to-left and CJK
	rtlCs := []comment{
		{"client.go", 152, 152, heb, cAnswered, ara},
		{"client.go", 160, 160, ara, cSent, ""},
		{"client.go", 172, 177, cjk, cSent, ""},
		{"عميل_الاتصال.go", 192, 192, ara, cDraft, ""},
		{"客户端_连接.go", 71, 75, cjk, cDraft, ""},
		{"לקוח_חיבור.go", 0, 0, heb, cDraft, ""},
	}
	add("atk-rtl-file-1440", 1440, 900, swap(setFile("داخلي/شبكة/", "عميل_الاتصال.go", "func (c *Client) call", rtlCs, ""), fileScreen(d, false)))
	add("atk-rtl-file-720", 720, 900, swap(setFile("内部/网络/", "客户端_连接_重试_策略.go", "func (c *Client) call", rtlCs, ""), fileScreen(d, false)))
	add("atk-rtl-tour", 1440, 900, func(g *G) {
		a, b, c, e, f := tourTitle, tourAnswer, tourPara1, tourPath1, tourNote
		defer func() { tourTitle, tourAnswer, tourPara1, tourPath1, tourNote = a, b, c, e, f }()
		tourTitle = "הקריאות מכבדות את המועד שלהן בזרם תקוע"
		tourAnswer = ara + " " + ara + " " + ara
		tourPara1 = "`write` " + cjk + " " + heb
		tourPath1 = "内部/网络/客户端_连接.go"
		tourNote = heb
		tourScreen(d, false, "")(g)
	})

	// ---- 6. long code lines under a margin column
	add("atk-longline-1440", 1440, 900, swap(setFile("", "", "", nil, longSrc()), fileScreen(d, false)))
	add("atk-longline-720", 720, 900, swap(setFile("", "", "", nil, longSrc()), fileScreen(d, false)))
	add("atk-longline-320", 320, 568, swap(setFile("", "", "", nil, longSrc()), fileScreen(d, false)))

	// ---- 7. a 13-inch screen split in two (720 each), and a 320 phone
	type sc struct {
		n string
		f func(g *G)
	}
	all := []sc{{"file", fileScreen(d, false)}, {"compose", fileScreen(d, true)}, {"review", reviewScreen(d)}, {"tail", reviewTail(d)},
		{"summon", summonScreen(d)}, {"queue", queueScreen(d, false)}, {"tour", tourScreen(d, false, "")}, {"tour-end", tourScreen(d, true, "")}}
	for _, s := range all {
		add("atk-split720-"+s.n, 720, 900, s.f)
		add("atk-phone320-"+s.n, 320, 568, s.f)
	}
	// the tour between its own breakpoint (1280) and the pane breakpoint (1100)
	add("atk-edge-tour-1279", 1279, 900, tourScreen(d, false, ""))
	add("atk-edge-tour-1280", 1280, 900, tourScreen(d, false, ""))
	add("atk-edge-file-1100", 1100, 900, fileScreen(d, false))
	add("atk-edge-file-1099", 1099, 900, fileScreen(d, false))
	// a long question and a long first option in the queue
	add("atk-queue-long", 1440, 900, func(g *G) {
		a, b := queueQuestion, queueOpt1
		defer func() { queueQuestion, queueOpt1 = a, b }()
		queueQuestion = strings.Repeat("Keep write for the handshake only, or remove it? Removing it touches 20 call sites. ", 3)
		queueOpt1 = "Keep it for the handshake and for the writer goroutine, and rename it to writeLocked"
		queueScreen(d, false)(g)
	})

	// ---- 8. scale: the note's own screens, rendered at DESIGN_SCALE
	add("atk-scale-file-dark", 1440, 900, fileScreen(d, false))
	add("atk-scale-file-light", 1440, 900, fileScreen(l, false))
	add("atk-scale-review-dark", 1440, 900, reviewScreen(d))
	add("atk-scale-tail-dark", 1440, 900, reviewTail(d))
	add("atk-scale-queue-dark", 1440, 900, queueScreen(d, false))
	add("atk-scale-compose-light", 1440, 900, fileScreen(l, true))

	// ---- 9. light theme where the note has no picture
	add("atk-light-tail", 1440, 900, reviewTail(l))
	add("atk-light-tour-end", 1440, 900, tourScreen(l, true, ""))
	add("atk-light-compose", 1440, 900, fileScreen(l, true))
	add("atk-light-modes", 1440, 620, summonModes(l))

	// ---- 10. colour-blind readers and greyscale
	for _, k := range []string{"deutan", "protan", "tritan", "grey"} {
		add("atk-cvd-"+k+"-file-dark", 1440, 900, fileScreen(cvd(d, k), false))
		add("atk-cvd-"+k+"-review-dark", 1440, 900, reviewScreen(cvd(d, k)))
		add("atk-cvd-"+k+"-queue-dark", 1440, 900, queueScreen(cvd(d, k), false))
		add("atk-cvd-"+k+"-file-light", 1440, 900, fileScreen(cvd(l, k), false))
		add("atk-cvd-"+k+"-review-light", 1440, 900, reviewScreen(cvd(l, k)))
	}
}
