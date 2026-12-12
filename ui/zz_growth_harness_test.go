package ui

// The growth harness: measures, per axis, how the review build and the
// frames that take a review in grow when the axis doubles. It measures and
// asserts nothing; it runs only on demand:
//
//	KAAGAZ_GROWTH=1 go test ./ui -run TestGrowthHarness -v -timeout 60m
//
// KAAGAZ_GROWTH_AXIS=files,lines limits it to some axes;
// KAAGAZ_GROWTH_OUT=path also writes the tables there;
// KAAGAZ_GROWTH_REPS=n repeats each size n times (default 3; medians);
// KAAGAZ_GROWTH_DIV=d divides every size by d (a smoke run).

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

func gaxes() []gaxis {
	return []gaxis{
		gaxisFiles(125, 250, 500, 1000),
		gaxisLines(5000, 10000, 20000, 40000),
		gaxisDecls(100, 200, 400, 800),
		gaxisComments(50, 100, 200, 400),
		gaxisMarks(false, 50, 100, 200, 400),
		gaxisMarks(true, 50, 100, 200, 400),
		gaxisRenames(false, 125, 250, 500, 1000),
		gaxisRenames(true, 125, 250, 500, 1000),
	}
}

func TestGrowthHarness(t *testing.T) {
	if os.Getenv("KAAGAZ_GROWTH") == "" {
		t.Skip("measuring harness; run with KAAGAZ_GROWTH=1")
	}
	reps := 3
	if n, err := strconv.Atoi(os.Getenv("KAAGAZ_GROWTH_REPS")); err == nil && n > 0 {
		reps = n
	}
	only := os.Getenv("KAAGAZ_GROWTH_AXIS")
	var out strings.Builder
	head, _ := gitHead()
	fmt.Fprintf(&out, "growth harness at %s, %d reps, medians\n", head, reps)
	for _, ax := range gaxes() {
		if only != "" && !slices.Contains(strings.Split(only, ","), ax.name) {
			continue
		}
		type row struct {
			n     int
			items int
			marks int
			st    map[string]gcost
			ui    gframes
		}
		var rows []row
		for _, n := range ax.sizes {
			if d, err := strconv.Atoi(os.Getenv("KAAGAZ_GROWTH_DIV")); err == nil && d > 0 {
				n /= d // a smoke run
			}
			sc := ax.scene(t, n)
			var pipes []map[string]gcost
			var lands, scrolls, afters []gcost
			items, marks := 0, 0
			for r := 0; r < reps; r++ {
				store := reviewdoc.NewMemStore()
				if sc.marks != nil {
					sc.marks(t, store)
				}
				p, k, m := gpipeline(t, sc.root, store)
				pipes = append(pipes, p)
				items, marks = k, m
				store = reviewdoc.NewMemStore()
				if sc.marks != nil {
					sc.marks(t, store)
				}
				f := grunUI(t, sc, store)
				lands, scrolls, afters = append(lands, f.landing), append(scrolls, f.scroll), append(afters, f.after)
			}
			st := map[string]gcost{}
			for _, s := range gstages {
				var cs []gcost
				for _, p := range pipes {
					cs = append(cs, p[s])
				}
				st[s] = gmedian(cs)
			}
			rows = append(rows, row{n, items, marks, st, gframes{gmedian(lands), gmedian(scrolls), gmedian(afters)}})
			t.Logf("%s n=%d done", ax.name, n)
		}
		fmt.Fprintf(&out, "\n== axis %s ==\n", ax.name)
		fmt.Fprintf(&out, "%-8s %6s", "measure", "")
		for _, r := range rows {
			fmt.Fprintf(&out, " | n=%-5d it=%d mk=%d", r.n, r.items, r.marks)
		}
		out.WriteString("\n")
		line := func(name string, get func(row) gcost) {
			for _, unit := range []string{"ms", "allocs"} {
				fmt.Fprintf(&out, "%-8s %6s", name, unit)
				for i, r := range rows {
					c := get(r)
					v := float64(c.d.Microseconds()) / 1000
					if unit == "allocs" {
						v = float64(c.allocs)
					}
					ratio := ""
					if i > 0 {
						p := get(rows[i-1])
						pv := float64(p.d.Microseconds()) / 1000
						if unit == "allocs" {
							pv = float64(p.allocs)
						}
						if pv > 0 {
							ratio = fmt.Sprintf("x%.2f", v/pv)
						}
					}
					fmt.Fprintf(&out, " | %10.1f %7s", v, ratio)
				}
				out.WriteString("\n")
			}
		}
		for _, s := range gstages {
			line(s, func(r row) gcost { return r.st[s] })
		}
		line("landing", func(r row) gcost { return r.ui.landing })
		line("scroll", func(r row) gcost { return r.ui.scroll })
		if rows[0].ui.after != (gcost{}) {
			line("after", func(r row) gcost { return r.ui.after })
		}
	}
	t.Log("\n" + out.String())
	if p := os.Getenv("KAAGAZ_GROWTH_OUT"); p != "" {
		if err := os.WriteFile(p, []byte(out.String()), 0o644); err != nil {
			t.Error(err)
		}
	}
}

func gitHead() (string, error) {
	b, err := testgit.Command("", "rev-parse", "--short", "HEAD").Output()
	return strings.TrimSpace(string(b)), err
}

// TestGrowthProfile runs one stage of one axis at one size, for a profile:
//
//	KAAGAZ_GROWTH_PROF=lines:20000:open go test ./ui -run TestGrowthProfile -cpuprofile cpu.out
//
// The stage is open (reviewdoc.Open, 5 times) or landing (one landing frame).
func TestGrowthProfile(t *testing.T) {
	spec := strings.Split(os.Getenv("KAAGAZ_GROWTH_PROF"), ":")
	if len(spec) != 3 {
		t.Skip("set KAAGAZ_GROWTH_PROF=axis:n:stage")
	}
	n, _ := strconv.Atoi(spec[1])
	for _, ax := range gaxes() {
		if ax.name != spec[0] {
			continue
		}
		sc := ax.scene(t, n)
		switch spec[2] {
		case "open":
			l, facts := gbuild(t, sc.root)
			for i := 0; i < 5; i++ {
				if _, err := reviewdoc.Open(reviewdoc.NewMemStore(), l, reviewdoc.Options{Facts: facts}); err != nil {
					t.Fatal(err)
				}
			}
		case "landing":
			store := reviewdoc.NewMemStore()
			if sc.marks != nil {
				sc.marks(t, store)
			}
			f := grunUI(t, sc, store)
			t.Logf("landing %v allocs %d", f.landing.d, f.landing.allocs)
		}
		return
	}
	t.Fatalf("no axis %s", spec[0])
}
