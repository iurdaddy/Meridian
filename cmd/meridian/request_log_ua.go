package main

import "fmt"

// UA preset filter for request logs. Matching is a case-insensitive
// substring on the original client UA, so version suffixes never matter
// (SenPlayer/6.4.3 and SenPlayer/6.2.3 both match "senplayer", and any
// variant carrying the product token matches too).
// Ordered by community popularity (SenPlayer and Rex pinned first).
var requestLogUAPresets = []string{
	"senplayer", "rex", "infuse", "vidhub", "hills", "yamby",
	"fileball", "forward", "lenna", "eplayerx", "capyplayer",
	"nplayer", "vlc", "emby", "jellyfin",
}

// Token must start at a word boundary so e.g. "nplayer" does not match
// inside "senplayer".
func requestLogUAContains(token string) string {
	// Short/generic names need a delimiter after the token too, so "rex"
	// does not match "RexPlayer" and "forward" does not match prose.
	if token == "rex" || token == "forward" {
		var parts []string
		for _, suffix := range []string{"", "/*", " *", ";*", "(*", "_*"} {
			parts = append(parts,
				"lower(request_logs.user_agent) GLOB '"+token+suffix+"'",
				"lower(request_logs.user_agent) GLOB '*[^a-z]"+token+suffix+"'")
		}
		return "(" + joinOr(parts) + ")"
	}
	return "(lower(request_logs.user_agent) GLOB '" + token + "*'" +
		" OR lower(request_logs.user_agent) GLOB '*[^a-z]" + token + "*')"
}

func joinOr(parts []string) string {
	out := parts[0]
	for _, p := range parts[1:] {
		out += " OR " + p
	}
	return out
}

func (f RequestLogFilter) uaConditions() ([]string, error) {
	switch f.UA {
	case "", "all":
		return nil, nil
	case "browser":
		return []string{requestLogBrowserUA}, nil
	case "other":
		cond := "NOT " + requestLogBrowserUA
		for _, token := range requestLogUAPresets {
			cond += " AND NOT " + requestLogUAContains(token)
		}
		return []string{"(" + cond + ")"}, nil
	default:
		for _, token := range requestLogUAPresets {
			if f.UA == token {
				return []string{requestLogUAContains(token)}, nil
			}
		}
		return nil, fmt.Errorf("invalid UA filter")
	}
}
