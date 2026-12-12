package giosurface

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

func TestShapeLineMaxMetricsAcrossRuns(t *testing.T) {
	r := newRenderer(false)
	r.scale = 1
	small := port.FontSpec{Family: "Go Mono", Size: 12}
	large := port.FontSpec{Family: "Go Mono", Size: 24, Weight: 700}

	slSmall := r.ShapeLine("abc", []port.FontRun{{Len: 3, Font: small}})
	slLarge := r.ShapeLine("XYZ", []port.FontRun{{Len: 3, Font: large}})
	// Small run first, large run second: out.Metrics must reflect max Ascent/Descent, not glyphs[0].
	slMixed := r.ShapeLine("abcXYZ", []port.FontRun{
		{Len: 3, Font: small},
		{Len: 3, Font: large},
	})

	if slLarge.Metrics.Ascent <= slSmall.Metrics.Ascent {
		t.Fatalf("expected large ascent (%v) > small ascent (%v)", slLarge.Metrics.Ascent, slSmall.Metrics.Ascent)
	}
	if slMixed.Metrics.Ascent < slLarge.Metrics.Ascent-0.01 {
		t.Fatalf("ShapeLine mixed Ascent=%v < large Ascent=%v (small=%v)", slMixed.Metrics.Ascent, slLarge.Metrics.Ascent, slSmall.Metrics.Ascent)
	}
	if slMixed.Metrics.Descent < slLarge.Metrics.Descent-0.01 {
		t.Fatalf("ShapeLine mixed Descent=%v < large Descent=%v (small=%v)", slMixed.Metrics.Descent, slLarge.Metrics.Descent, slSmall.Metrics.Descent)
	}
}
