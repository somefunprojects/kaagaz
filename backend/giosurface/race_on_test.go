//go:build race

package giosurface

// raceEnabled: the race detector is on. It slows every memory access
// several times over and adds its own shadow memory to the resident set, so
// tests whose measure is wall-clock time or RSS skip under it (each says
// why); tests that count operations run either way.
const raceEnabled = true
