package main

import (
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// looks are the demo host's named looks (-look): what a host that owns
// colours would hand the editor. "" is the editor's own dark look.
var looks = map[string]*view.Theme{
	"": nil,
	// Ayu Dark, from the ayu-colors palette (comment flattened over the
	// canvas: the palette's is translucent).
	"ayu-dark": {
		// A look names faces and sizes too; left unset they are the look's
		// own defaults (13), not the editor's without a look (14).
		Code:   port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14},
		Canvas: 0x0D1017FF, Panel: 0x0B0E14FF, Floating: 0x141821FF, Hairline: 0x1B1F29FF, ControlBorder: 0x3D424DFF,
		Text: 0xBFBDB6FF, Secondary: 0x8A9199FF, Tertiary: 0x6C7380FF, LineNumber: 0x5A6378FF,
		You: 0x59C2FFFF, Agent: 0xD2A6FFFF, NeedsYou: 0xE6B450FF, Added: 0x7FD962FF, Removed: 0xF26D78FF,
		Syntax: view.Syntax{
			Keyword: 0xFF8F40FF, String: 0xAAD94CFF, Comment: 0x656C76FF, Number: 0xD2A6FFFF, Type: 0x59C2FFFF,
			Punct: 0xF29668FF, Func: 0xFFB454FF, Field: 0xF07178FF,
		},
	},
}
