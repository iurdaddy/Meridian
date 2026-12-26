package main

import "fmt"

// UA preset filter for request logs. Matching is a case-insensitive
// substring on the original client UA, so version suffixes never matter
// (SenPlayer/6.4.3 and SenPlayer/6.2.3 both match "senplayer", and any
// variant carrying the product token matches too).
var requestLogUAPresets = []string{
	"senplayer", "infuse", "vidhub", "fileball", "hills",
	"yamby", "nplayer", "vlc", "emby", "jellyfin",
}

// Token must start at a word boundary so e.g. "nplayer" does not match
// inside "senplayer".
func requestLogUAContains(token string) string {
	return "(lower(request_logs.user_agent) GLOB '" + token + "*'" +
		" OR lower(request_logs.user_agent) GLOB '*[^a-z]" + token + "*')"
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
