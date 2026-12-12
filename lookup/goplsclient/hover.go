package goplsclient

import (
	"cmp"
	"context"
	"encoding/json"
	"strings"
)

// HoverCap bounds Hover's text in bytes, cut on a rune boundary, so a huge
// doc comment does not ride through. GUESS: 64 KiB.
const HoverCap = 64 << 10

// Hover queries textDocument/hover at pos: gopls's plain text there
// (initialize asks for plaintext), "" none.
func (c *Client) Hover(ctx context.Context, pos Position) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := cmp.Or(ctx.Err(), c.checkAlive("")); err != nil { // not even the file read
		return "", err
	}
	uri, lspPos, _, err := c.positionToLSP(pos)
	var res struct{ Contents json.RawMessage }
	if err == nil {
		_, err = c.call(ctx, "textDocument/hover", map[string]any{"textDocument": lspTextDocumentIdentifier{URI: uri}, "position": lspPos}, &res)
	}
	if err = cmp.Or(ctx.Err(), err); err != nil { // the context's first
		return "", err
	}
	s := hoverText(res.Contents) // valid UTF-8, as JSON decodes it: a cut rune is dropped whole
	return strings.ToValidUTF8(s[:min(len(s), HoverCap)], ""), nil
}

// hoverText is a hover's contents in any shape: MarkupContent, a
// MarkedString (a string or {language, value}), or an array of them
// (joined by a blank line); else "".
func hoverText(raw json.RawMessage) string {
	var s string
	var v struct{ Value string }
	var arr []json.RawMessage
	switch {
	case json.Unmarshal(raw, &s) == nil:
		return s
	case json.Unmarshal(raw, &v) == nil:
		return v.Value
	case json.Unmarshal(raw, &arr) == nil:
		parts := []string{}
		for _, e := range arr {
			if t := hoverText(e); t != "" {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, "\n\n")
	}
	return ""
}
