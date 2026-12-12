package agentport

import "strings"

// Route is the way a batch travels to an agent (R26). What a route can
// know about arrival differs, and so does the last delivery state a batch can
// honestly reach on it:
//
//   - RouteACP: the editor holds an ACP connection (agentport/acp). Held,
//     Sending, Delivered, then Done or Failed; Uncertain if the connection
//     fails. Answers come back.
//   - RouteHarness: a harness that holds the session. No Port for it is
//     built yet; the name is kept so that a batch recorded with a
//     "harness:" target still reads as on this route.
//   - RouteText: plain text typed into a terminal agent's session or put on
//     the clipboard (agentport/textsink). Held, Sending, HandedOver. Never
//     Delivered, and no answer comes back.
type Route string

const (
	RouteACP     Route = "acp"
	RouteHarness Route = "harness"
	RouteText    Route = "text"
)

// routeSep separates the route from the route's own session id in a routed
// SessionID: "harness:abc".
const routeSep = ":"

// Routed returns the SessionID that names session id on route r. The route
// is part of the id, so a batch bound to it (comments.Batch.Target) is bound
// to the route as well: it can never go by another route, after a restart
// or otherwise. Choosing another route is a human act: abandon or withdraw
// the batch and send its comments again to the other route's session.
func Routed(r Route, id SessionID) SessionID { return SessionID(string(r) + routeSep + string(id)) }

// RouteOf returns the route a routed SessionID names, or "" if it names none
// (a session id with no route prefix).
func RouteOf(id SessionID) Route {
	r, _, ok := strings.Cut(string(id), routeSep)
	if !ok {
		return ""
	}
	switch Route(r) {
	case RouteACP, RouteHarness, RouteText:
		return Route(r)
	}
	return ""
}
