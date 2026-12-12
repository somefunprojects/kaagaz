//go:build !darwin

package giosurface

// emojiFamily is empty: no emoji font is loaded here, so clusters asking
// for emoji presentation are shaped like any other text.
const emojiFamily = ""

// fallbackPaths is empty: only Gio's own system font scan falls back.
var fallbackPaths []string
