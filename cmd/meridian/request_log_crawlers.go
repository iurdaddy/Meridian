package main

import (
	"fmt"
	"net"
	"strings"
)

// Use the original client UA, never the site's rewritten upstream UA. The
// predicate is evaluated before LIMIT and shared with the report's UA ranking.
// Keep all source rows so that false positives can always be inspected.
// Embedded players can use a browser engine. Prefer their explicit product
// tokens over the generic Mozilla prefix, even on 404 and 429 responses.
const requestLogBrowserUA = `(user_agent LIKE 'Mozilla/%'
	AND user_agent NOT LIKE '%SenPlayer/%'
	AND user_agent NOT LIKE '%Infuse/%'
	AND user_agent NOT LIKE '%Emby Theater/%'
	AND user_agent NOT LIKE '%Emby for %'
	AND user_agent NOT LIKE '%EmbyMobile/%'
	AND lower(user_agent) NOT LIKE '%vidhub%'
	AND lower(user_agent) NOT LIKE '%fileball%'
	AND lower(user_agent) NOT LIKE '%hills%'
	AND lower(user_agent) NOT LIKE '%yamby%'
	AND lower(user_agent) NOT LIKE '%nplayer%'
	AND lower(user_agent) NOT LIKE '%vlc%'
	AND lower(user_agent) NOT LIKE '%jellyfin%'
	AND lower(user_agent) NOT LIKE '%rex/%'
	AND lower(user_agent) NOT LIKE '%forward/%'
	AND lower(user_agent) NOT LIKE '%lenna%'
	AND lower(user_agent) NOT LIKE '%eplayerx%'
	AND lower(user_agent) NOT LIKE '%capyplayer%')`

const requestLogBrowserError = `(status_code IN (404,429)
	AND resource_category IN ('api','')
	AND client_ip NOT IN ('','unknown')
	AND ` + requestLogBrowserUA + `
	AND lower(path) NOT GLOB '/emby/*')`

const requestLogBotOrProbe = `(
	lower(request_logs.user_agent) GLOB '*bot/*'
	OR lower(request_logs.user_agent) GLOB '*bot;*'
	OR lower(request_logs.user_agent) GLOB '*bot)*'
	OR lower(request_logs.user_agent) GLOB '*bot'
	OR lower(request_logs.user_agent) GLOB '*crawler*'
	OR lower(request_logs.user_agent) GLOB '*spider*'
	OR lower(request_logs.user_agent) GLOB '*bot *'
	OR lower(request_logs.user_agent) GLOB '*claude-user*'
	OR lower(request_logs.user_agent) GLOB '*chatgpt-user*'
	OR lower(request_logs.user_agent) GLOB '*facebookexternalhit/*'
	OR lower(request_logs.user_agent) GLOB '*censysinspect*'
	OR lower(request_logs.user_agent) GLOB '*zgrab/*'
	OR (request_logs.status_code IN (404,429) AND (
		lower(request_logs.path) IN ('/.env','/.git/config','/wp-login.php','/xmlrpc.php','/phpinfo.php','/wp-config.php','/server-status')
		OR lower(request_logs.path) GLOB '/.env.*'
		OR lower(request_logs.path) GLOB '/wp-admin/*'
		OR lower(request_logs.path) GLOB '/wp-content/*'
		OR lower(request_logs.path) GLOB '/phpmyadmin/*'
	))
)`

// The broad view already matches every rotating browser, so skip the grouping
// query on the default log view and in Telegram.
const requestLogBrowserOrCrawler = "(" + requestLogBrowserUA + " OR " + requestLogBotOrProbe + ")"

const requestLogCrawlerPredicate = `(` + requestLogBotOrProbe + `
	OR (` + requestLogBrowserError + ` AND
		(request_logs.site_id, request_logs.client_ip, request_logs.recorded_at_ms / 120000) IN (
			SELECT site_id, client_ip, recorded_at_ms / 120000
			FROM request_logs WHERE ` + requestLogBrowserError + `
			GROUP BY site_id, client_ip, recorded_at_ms / 120000
			HAVING COUNT(DISTINCT user_agent) >= 3
				OR (COUNT(DISTINCT user_agent) >= 2 AND COUNT(DISTINCT path) = 1)
		)
	)
)`

// Operators can narrow a view without modifying the classifier or deleting
// history. IP addresses match exactly, UA fragments are literal, not patterns.
func (f RequestLogFilter) crawlerConditions() ([]string, []any, error) {
	var conditions []string
	var args []any
	switch f.Crawlers {
	case "", "all":
	case "hide_browser":
		conditions = append(conditions, "NOT "+requestLogBrowserOrCrawler)
	case "only_browser":
		conditions = append(conditions, requestLogBrowserOrCrawler)
	case "hide":
		conditions = append(conditions, "NOT "+requestLogCrawlerPredicate)
	case "only":
		conditions = append(conditions, requestLogCrawlerPredicate)
	default:
		return nil, nil, fmt.Errorf("invalid crawler filter")
	}
	if len(f.Exclude) > 1024 {
		return nil, nil, fmt.Errorf("排除条件过长")
	}
	for _, raw := range strings.FieldsFunc(f.Exclude, func(r rune) bool { return r == ',' || r == '，' }) {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		if len(args) >= 8 {
			return nil, nil, fmt.Errorf("最多可排除 8 个 IP 或客户端 UA 关键词")
		}
		if ip := net.ParseIP(value); ip != nil {
			conditions = append(conditions, "request_logs.client_ip <> ?")
			args = append(args, ip.String())
		} else {
			conditions = append(conditions, "instr(lower(request_logs.user_agent), lower(?)) = 0")
			args = append(args, value)
		}
	}
	return conditions, args, nil
}
