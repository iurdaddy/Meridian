package main

// Egress routing （出口线路）: each site chooses how Meridian reaches its
// upstream.
//
//   - direct: this host dials the upstream itself （本机直连， the default).
//   - route: a third-party reverse-proxy line. The request is forwarded to
//     the route URL (template may contain {suffix}, replaced with the site's
//     path suffix without the slash) with the site-relative path and query
//     appended, e.g. template https://proxy.example.com/{suffix} turns a
//     /fy site request for /emby/System/Info into
//     https://proxy.example.com/fy/emby/System/Info. The route service is
//     expected to know how to reach the real upstream from there. Prefix
//     lines instead use {upstream}: template
//     https://proxy.example.com/{upstream} expands to the prefix plus the
//     site target origin, e.g.
//     https://proxy.example.com/https://upstream.example/emby/System/Info.
//   - node: a proxy node. socks5/http/https nodes are dialed natively;
//     ss/vmess/vless/trojan/hysteria2 nodes run through a managed xray
//     kernel that exposes a local SOCKS5 inbound per node.
//
// A non-direct site never silently falls back to a direct connection: if the
// route or node is missing, disabled or unreachable, requests fail with a
// clear log line instead of leaking this host's IP to an upstream that may
// block it. Node credentials live only in the database; API responses never
// include the raw link or parsed secrets.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	egressTypeDirect = "direct"
	egressTypeRoute  = "route"
	egressTypeNode   = "node"
)

type egressRoute struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	URLTemplate string `json:"url_template"`
	Kind        string `json:"kind"`
	Enabled     bool   `json:"enabled"`
	SiteCount   int    `json:"site_count"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// Route kinds shown to users. New routes are only fixed or prefix; suffix
// is the legacy shared-template form kept working for existing routes.
const (
	egressRouteKindFixed  = "fixed"
	egressRouteKindPrefix = "prefix"
	egressRouteKindSuffix = "suffix"
)

func egressRouteKind(template string) string {
	switch {
	case strings.Contains(template, "{upstream}"):
		return egressRouteKindPrefix
	case strings.Contains(template, "{suffix}"):
		return egressRouteKindSuffix
	default:
		return egressRouteKindFixed
	}
}

// fillSiteEgressDisplay resolves each site's egress name and a safe
// detail line for cards/dashboard: route display address, or node
// protocol + server (never the node link, which carries credentials).
func (d *DB) fillSiteEgressDisplay(sites []Site) {
	routes := map[int64]egressRoute{}
	if rows, err := d.db.Query("SELECT id, name, url_template FROM egress_routes"); err == nil {
		for rows.Next() {
			var r egressRoute
			if rows.Scan(&r.ID, &r.Name, &r.URLTemplate) == nil {
				routes[r.ID] = r
			}
		}
		rows.Close()
	}
	nodes := map[int64]egressNode{}
	if rows, err := d.db.Query("SELECT id, name, protocol, server, port FROM egress_nodes"); err == nil {
		for rows.Next() {
			var n egressNode
			if rows.Scan(&n.ID, &n.Name, &n.Protocol, &n.Server, &n.Port) == nil {
				nodes[n.ID] = n
			}
		}
		rows.Close()
	}
	for i := range sites {
		switch sites[i].EgressType {
		case egressTypeRoute:
			if r, ok := routes[sites[i].EgressID]; ok {
				sites[i].EgressName = r.Name
				addr := r.URLTemplate
				kind := "固定地址"
				switch egressRouteKind(addr) {
				case egressRouteKindPrefix:
					kind = "前缀型"
					addr = strings.TrimSuffix(strings.TrimSuffix(addr, "{upstream}"), "/")
				case egressRouteKindSuffix:
					kind = "旧版后缀型"
				}
				sites[i].EgressDetail = kind + " · " + addr
			} else {
				sites[i].EgressName = "（已删除）"
			}
		case egressTypeNode:
			if n, ok := nodes[sites[i].EgressID]; ok {
				sites[i].EgressName = n.Name
				sites[i].EgressDetail = fmt.Sprintf("%s · %s:%d", n.Protocol, n.Server, n.Port)
			} else {
				sites[i].EgressName = "（已删除）"
			}
		default:
			sites[i].EgressName = "本机直连"
		}
	}
}

type egressNode struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Protocol       string `json:"protocol"`
	Server         string `json:"server"`
	Port           int    `json:"port"`
	Enabled        bool   `json:"enabled"`
	Source         string `json:"source"`
	SubscriptionID int64  `json:"subscription_id"`
	SiteCount      int    `json:"site_count"`
	NeedsKernel    bool   `json:"needs_kernel"`
	TrafficIn      int64  `json:"traffic_in"`
	TrafficOut     int64  `json:"traffic_out"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`

	// Stored only; never serialized.
	link       string
	configJSON string
}

func (n egressNode) kernelRequired() bool {
	switch n.Protocol {
	case "socks5", "http", "https":
		return false
	default:
		return true
	}
}

func normalizeEgressSelection(egressType string, egressID int64) (string, int64, error) {
	egressType = strings.ToLower(strings.TrimSpace(egressType))
	if egressType == "" {
		egressType = egressTypeDirect
	}
	switch egressType {
	case egressTypeDirect:
		return egressType, 0, nil
	case egressTypeRoute, egressTypeNode:
		if egressID <= 0 {
			return "", 0, fmt.Errorf("egress_id is required for egress_type %s", egressType)
		}
		return egressType, egressID, nil
	default:
		return "", 0, fmt.Errorf("egress_type must be direct, route or node")
	}
}

// validateEgressRouteTemplate checks a route URL template. {suffix} may
// appear in the path; the rest must be an absolute http/https URL without
// credentials, query or fragment.
func validateEgressRouteTemplate(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", fmt.Errorf("线路地址不能为空")
	}
	if len(value) > 2048 {
		return "", fmt.Errorf("线路地址过长")
	}
	if schemeEnd := strings.Index(value, "://"); schemeEnd >= 0 {
		authority := value[schemeEnd+3:]
		if strings.Contains(strings.SplitN(authority, "/", 2)[0], "{") {
			return "", fmt.Errorf("线路地址格式不对，请粘贴完整的 http/https 地址")
		}
	}
	if strings.Count(value, "{suffix}") > 1 {
		return "", fmt.Errorf("线路地址格式不对，请粘贴完整的 http/https 地址")
	}
	if strings.Count(value, "{upstream}") > 1 {
		return "", fmt.Errorf("线路地址格式不对，请粘贴完整的 http/https 地址")
	}
	if strings.Contains(value, "{suffix}") && strings.Contains(value, "{upstream}") {
		return "", fmt.Errorf("线路地址格式不对，请粘贴完整的 http/https 地址")
	}
	rest := strings.ReplaceAll(strings.ReplaceAll(value, "{suffix}", ""), "{upstream}", "")
	if strings.ContainsAny(rest, "{}") {
		return "", fmt.Errorf("线路地址格式不对，请粘贴完整的 http/https 地址，不要填写占位符")
	}
	probe := strings.ReplaceAll(strings.ReplaceAll(value, "{suffix}", "suffix"), "{upstream}", "https://upstream.example.com")
	parsed, err := url.Parse(probe)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("线路地址必须是 http/https 完整地址，如 https://proxy.example.com/sntp")
	}
	if parsed.User != nil {
		return "", fmt.Errorf("线路地址不能包含用户名密码")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("线路地址不能包含查询参数或 # 片段")
	}
	return strings.TrimSuffix(value, "/"), nil
}

// normalizeEgressRouteInput turns what the user pasted into the stored
// template. Fixed routes store the full address as-is. Prefix routes store
// prefix + "/{upstream}": the user may paste just the prefix
// (https://auto.example.com) or a full working address with an embedded
// upstream (https://auto.example.com/https://upstream.example.com), which
// is auto-detected and cut back to the prefix. Legacy suffix templates are
// only accepted when allowLegacy (editing an existing suffix route).
func normalizeEgressRouteInput(routeType, raw string, allowLegacy bool) (string, error) {
	value := strings.TrimSpace(raw)
	routeType = strings.ToLower(strings.TrimSpace(routeType))
	if routeType == "" {
		switch {
		case strings.Contains(value, "{upstream}") || embeddedUpstreamIndex(value) >= 0:
			routeType = egressRouteKindPrefix
		case strings.Contains(value, "{suffix}"):
			routeType = egressRouteKindSuffix
		default:
			routeType = egressRouteKindFixed
		}
	}
	switch routeType {
	case egressRouteKindFixed:
		if strings.ContainsAny(value, "{}") {
			return "", fmt.Errorf("固定地址直接粘贴完整地址，不要填写占位符")
		}
		return validateEgressRouteTemplate(value)
	case egressRouteKindPrefix:
		if strings.Contains(value, "{suffix}") {
			return "", fmt.Errorf("前缀型线路直接粘贴前缀地址，不要填写占位符")
		}
		if strings.Contains(value, "{upstream}") {
			return validateEgressRouteTemplate(value)
		}
		if idx := embeddedUpstreamIndex(value); idx >= 0 {
			value = strings.TrimSuffix(value[:idx], "/")
		}
		if strings.ContainsAny(value, "{}") {
			return "", fmt.Errorf("前缀型线路直接粘贴前缀地址，不要填写占位符")
		}
		return validateEgressRouteTemplate(strings.TrimSuffix(value, "/") + "/{upstream}")
	case egressRouteKindSuffix:
		if !allowLegacy {
			return "", fmt.Errorf("旧版后缀线路不能新建，请选择固定地址或前缀型")
		}
		return validateEgressRouteTemplate(value)
	default:
		return "", fmt.Errorf("线路类型只能是固定地址或前缀型")
	}
}

// embeddedUpstreamIndex finds a second http(s):// inside the path of a
// pasted prefix-route address, or -1.
func embeddedUpstreamIndex(value string) int {
	schemeEnd := strings.Index(value, "://")
	if schemeEnd < 0 {
		return -1
	}
	rest := value[schemeEnd+3:]
	for _, marker := range []string{"/https://", "/http://"} {
		if idx := strings.Index(rest, marker); idx >= 0 {
			return schemeEnd + 3 + idx
		}
	}
	return -1
}

// resolveEgressRouteBase expands {suffix} / {upstream} for one site and
// returns the base URL requests are forwarded to. suffix is the site path
// prefix ("/fy") or "" for host/port sites; targetURL is the site upstream
// (only its scheme://host[:port] origin fills {upstream}).
func resolveEgressRouteBase(template, suffix, targetURL string) (*url.URL, error) {
	name := strings.Trim(suffix, "/")
	if name == "" && strings.Contains(template, "{suffix}") {
		return nil, fmt.Errorf("域名站点不能使用旧版后缀线路，请用固定地址线路")
	}
	expanded := strings.ReplaceAll(template, "{suffix}", name)
	prefixLine := strings.Contains(template, "{upstream}")
	if prefixLine {
		target, err := url.Parse(strings.TrimSpace(targetURL))
		if err != nil || target.Host == "" || (target.Scheme != "http" && target.Scheme != "https") {
			return nil, fmt.Errorf("前缀型线路需要站点有有效的上游地址")
		}
		origin := target.Scheme + "://" + target.Host
		expanded = strings.ReplaceAll(expanded, "{upstream}", origin)
	}
	parsed, err := url.Parse(expanded)
	if err != nil || parsed.Host == "" {
		return nil, fmt.Errorf("invalid egress route template")
	}
	if !prefixLine {
		// Collapse duplicate slashes from template joins. Prefix lines keep
		// the "//" of the embedded upstream URL intact.
		for strings.Contains(parsed.Path, "//") {
			parsed.Path = strings.ReplaceAll(parsed.Path, "//", "/")
		}
	}
	parsed.Path = strings.TrimSuffix(parsed.Path, "/")
	parsed.RawPath = ""
	return parsed, nil
}

// egressRouteRequestURL joins the route base with the site-relative request
// path. The target URL's own base path is part of the site-relative path the
// caller passes in, so the route service sees exactly what the upstream
// would have seen, prefixed by the route path.
func egressRouteRequestURL(base *url.URL, requestPath string) *url.URL {
	out := *base
	if requestPath == "" {
		requestPath = "/"
	}
	if !strings.HasPrefix(requestPath, "/") {
		requestPath = "/" + requestPath
	}
	out.Path = base.Path + requestPath
	out.RawPath = ""
	return &out
}

func (d *DB) listEgressRoutes() ([]egressRoute, error) {
	rows, err := d.db.Query(`SELECT r.id, r.name, r.url_template, r.enabled, r.created_at, r.updated_at,
		(SELECT COUNT(*) FROM sites s WHERE s.egress_type='route' AND s.egress_id=r.id)
		FROM egress_routes r ORDER BY r.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	routes := []egressRoute{}
	for rows.Next() {
		var route egressRoute
		var enabled int
		if err := rows.Scan(&route.ID, &route.Name, &route.URLTemplate, &enabled, &route.CreatedAt, &route.UpdatedAt, &route.SiteCount); err != nil {
			return nil, err
		}
		route.Enabled = enabled == 1
		route.Kind = egressRouteKind(route.URLTemplate)
		routes = append(routes, route)
	}
	return routes, rows.Err()
}

func (d *DB) getEgressRoute(id int64) (*egressRoute, error) {
	var route egressRoute
	var enabled int
	err := d.db.QueryRow(`SELECT r.id, r.name, r.url_template, r.enabled, r.created_at, r.updated_at,
		(SELECT COUNT(*) FROM sites s WHERE s.egress_type='route' AND s.egress_id=r.id)
		FROM egress_routes r WHERE r.id=?`, id).
		Scan(&route.ID, &route.Name, &route.URLTemplate, &enabled, &route.CreatedAt, &route.UpdatedAt, &route.SiteCount)
	if err != nil {
		return nil, err
	}
	route.Enabled = enabled == 1
	route.Kind = egressRouteKind(route.URLTemplate)
	return &route, nil
}

func (d *DB) listEgressNodes() ([]egressNode, error) {
	rows, err := d.db.Query(`SELECT n.id, n.name, n.protocol, n.server, n.port, n.enabled, n.source, n.subscription_id, n.created_at, n.updated_at, n.traffic_in, n.traffic_out,
		(SELECT COUNT(*) FROM sites s WHERE s.egress_type='node' AND s.egress_id=n.id)
		FROM egress_nodes n ORDER BY n.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	nodes := []egressNode{}
	for rows.Next() {
		var node egressNode
		var enabled int
		if err := rows.Scan(&node.ID, &node.Name, &node.Protocol, &node.Server, &node.Port, &enabled, &node.Source, &node.SubscriptionID, &node.CreatedAt, &node.UpdatedAt, &node.TrafficIn, &node.TrafficOut, &node.SiteCount); err != nil {
			return nil, err
		}
		node.Enabled = enabled == 1
		node.NeedsKernel = node.kernelRequired()
		pendingIn, pendingOut := pendingEgressNodeTraffic(node.ID)
		node.TrafficIn += pendingIn
		node.TrafficOut += pendingOut
		nodes = append(nodes, node)
	}
	return nodes, rows.Err()
}

func (d *DB) getEgressNode(id int64, withSecrets bool) (*egressNode, error) {
	var node egressNode
	var enabled int
	err := d.db.QueryRow(`SELECT n.id, n.name, n.protocol, n.server, n.port, n.enabled, n.source, n.subscription_id, n.created_at, n.updated_at, n.link, n.config_json, n.traffic_in, n.traffic_out,
		(SELECT COUNT(*) FROM sites s WHERE s.egress_type='node' AND s.egress_id=n.id)
		FROM egress_nodes n WHERE n.id=?`, id).
		Scan(&node.ID, &node.Name, &node.Protocol, &node.Server, &node.Port, &enabled, &node.Source, &node.SubscriptionID, &node.CreatedAt, &node.UpdatedAt, &node.link, &node.configJSON, &node.TrafficIn, &node.TrafficOut, &node.SiteCount)
	if err != nil {
		return nil, err
	}
	node.Enabled = enabled == 1
	node.NeedsKernel = node.kernelRequired()
	if !withSecrets {
		node.link = ""
		node.configJSON = ""
	}
	return &node, nil
}

// validateEgressAssignment ensures the referenced route/node exists and is
// enabled. Called when a site is created/updated so a typo cannot silently
// strand a site on a dead egress.
func (d *DB) validateEgressAssignment(egressType string, egressID int64, pathPrefix string) error {
	switch egressType {
	case egressTypeDirect:
		return nil
	case egressTypeRoute:
		route, err := d.getEgressRoute(egressID)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("所选反代线路不存在，请先在「出口线路」里添加")
		}
		if err != nil {
			return err
		}
		if !route.Enabled {
			return fmt.Errorf("所选反代线路「%s」已停用", route.Name)
		}
		if strings.Trim(pathPrefix, "/") == "" && strings.Contains(route.URLTemplate, "{suffix}") {
			return fmt.Errorf("域名站点不能使用旧版后缀线路，请用固定地址线路")
		}
		return nil
	case egressTypeNode:
		node, err := d.getEgressNode(egressID, false)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("所选代理节点不存在，请先在「出口线路」里导入")
		}
		if err != nil {
			return err
		}
		if !node.Enabled {
			return fmt.Errorf("所选代理节点「%s」已停用", node.Name)
		}
		return nil
	default:
		return fmt.Errorf("egress_type must be direct, route or node")
	}
}

// resolvedEgress is the runtime form of a site's egress selection, captured
// when the site instance starts. Changing a route/node restarts the sites
// that use it, so instances never hold stale egress state.
type resolvedEgress struct {
	typ       string
	name      string
	routeBase *url.URL
	// mediaRedirectRelay mirrors the site's 媒体302经VPS中转 toggle.
	mediaRedirectRelay bool
	dial               func(ctx context.Context, network, address string) (net.Conn, error)
}

func (e *resolvedEgress) isRoute() bool { return e != nil && e.typ == egressTypeRoute }
func (e *resolvedEgress) isNode() bool  { return e != nil && e.typ == egressTypeNode }

// resolveSiteEgress loads and prepares the egress for one site. Any problem
// is an error: the site must not start (or must fail requests) rather than
// fall back to a direct connection.
func (pm *ProxyManager) resolveSiteEgress(site Site) (*resolvedEgress, error) {
	egressType, egressID, err := normalizeEgressSelection(site.EgressType, site.EgressID)
	if err != nil {
		return nil, err
	}
	switch egressType {
	case egressTypeDirect:
		return &resolvedEgress{typ: egressTypeDirect, name: "本机直连"}, nil
	case egressTypeRoute:
		if pm.database == nil {
			return nil, fmt.Errorf("egress route unavailable: database not configured")
		}
		route, err := pm.database.getEgressRoute(egressID)
		if err != nil {
			return nil, fmt.Errorf("egress route %d not found (fail closed, no direct fallback)", egressID)
		}
		if !route.Enabled {
			return nil, fmt.Errorf("egress route %q is disabled (fail closed, no direct fallback)", route.Name)
		}
		base, err := resolveEgressRouteBase(route.URLTemplate, site.PathPrefix, site.TargetURL)
		if err != nil {
			return nil, fmt.Errorf("egress route %q: %w", route.Name, err)
		}
		return &resolvedEgress{typ: egressTypeRoute, name: route.Name, routeBase: base, mediaRedirectRelay: site.MediaRedirectRelay}, nil
	case egressTypeNode:
		if pm.database == nil {
			return nil, fmt.Errorf("egress node unavailable: database not configured")
		}
		node, err := pm.database.getEgressNode(egressID, true)
		if err != nil {
			return nil, fmt.Errorf("egress node %d not found (fail closed, no direct fallback)", egressID)
		}
		if !node.Enabled {
			return nil, fmt.Errorf("egress node %q is disabled (fail closed, no direct fallback)", node.Name)
		}
		dial, err := egressNodeDialer(pm.database, *node)
		if err != nil {
			return nil, fmt.Errorf("egress node %q: %w (fail closed, no direct fallback)", node.Name, err)
		}
		return &resolvedEgress{typ: egressTypeNode, name: node.Name, dial: wrapEgressNodeDial(node.ID, dial)}, nil
	}
	return nil, fmt.Errorf("unknown egress type %q", egressType)
}

// restartEgressSites restarts every enabled site using the given egress so
// route/node edits take effect immediately.
func (a *App) restartEgressSites(egressType string, egressID int64) error {
	sites, err := a.db.ListSites()
	if err != nil {
		return err
	}
	var firstErr error
	for _, site := range sites {
		if site.EgressType != egressType || site.EgressID != egressID || !site.Enabled {
			continue
		}
		if err := a.pm.StartSite(site); err != nil {
			// Fail closed: a site whose egress is now broken must stop
			// serving instead of keeping the previous egress (or worse,
			// falling back to a direct connection).
			_ = a.pm.StopSite(site.ID)
			log.Printf("[%s] restart after egress change failed, site stopped (fail closed): %v", site.Name, err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

type egressAssignment struct {
	SiteID     int64  `json:"site_id"`
	SiteName   string `json:"site_name"`
	PathPrefix string `json:"path_prefix"`
	PublicHost string `json:"public_host"`
	Enabled    bool   `json:"enabled"`
	EgressType string `json:"egress_type"`
	EgressID   int64  `json:"egress_id"`
	EgressName string `json:"egress_name"`
	// MediaRedirectRelay is the per-site 媒体302经VPS中转 toggle.
	MediaRedirectRelay bool `json:"media_redirect_relay"`
	// MainVideoStreamMode lets the card grey out 302中转 for 跳转直连 sites.
	MainVideoStreamMode string `json:"main_video_stream_mode"`
}

func (a *App) egressOverview() (map[string]interface{}, error) {
	routes, err := a.db.listEgressRoutes()
	if err != nil {
		return nil, err
	}
	nodes, err := a.db.listEgressNodes()
	if err != nil {
		return nil, err
	}
	sites, err := a.db.ListSites()
	if err != nil {
		return nil, err
	}
	routeNames := map[int64]string{}
	for _, route := range routes {
		routeNames[route.ID] = route.Name
	}
	nodeNames := map[int64]string{}
	for _, node := range nodes {
		nodeNames[node.ID] = node.Name
	}
	assignments := make([]egressAssignment, 0, len(sites))
	for _, site := range sites {
		assignment := egressAssignment{
			SiteID: site.ID, SiteName: site.Name, PathPrefix: site.PathPrefix,
			PublicHost: site.PublicHost, Enabled: site.Enabled,
			EgressType: site.EgressType, EgressID: site.EgressID, EgressName: "本机直连", MediaRedirectRelay: site.MediaRedirectRelay, MainVideoStreamMode: site.MainVideoStreamMode,
		}
		switch site.EgressType {
		case egressTypeRoute:
			assignment.EgressName = routeNames[site.EgressID]
			if assignment.EgressName == "" {
				assignment.EgressName = "（线路已删除）"
			}
		case egressTypeNode:
			assignment.EgressName = nodeNames[site.EgressID]
			if assignment.EgressName == "" {
				assignment.EgressName = "（节点已删除）"
			}
		}
		assignments = append(assignments, assignment)
	}
	subscriptions, _ := a.db.listEgressSubscriptions()
	testResults, _ := a.db.listEgressTestResults()
	return map[string]interface{}{
		"routes":               routes,
		"nodes":                nodes,
		"assignments":          assignments,
		"kernel":               egressKernelStatus(a.db),
		"subscriptions":        subscriptions,
		"manual_group_enabled": a.db.egressManualGroupEnabled(),
		"test_results":         testResults,
	}, nil
}

// handleEgress serves /api/egress and everything under it:
//
//	GET    /api/egress                              overview
//	POST   /api/egress/routes                       create route
//	PUT    /api/egress/routes/{id}                  update route
//	DELETE /api/egress/routes/{id}                  delete route
//	POST   /api/egress/routes/{id}/test             latency probe
//	POST   /api/egress/nodes/import                 import node links (paste)
//	POST   /api/egress/nodes/subscription           fetch+import subscription
//	DELETE /api/egress/nodes/subscription           delete all subscription nodes (in-use protected)
//	PUT    /api/egress/nodes/{id}                   rename / enable / disable
//	DELETE /api/egress/nodes/{id}                   delete node
//	POST   /api/egress/nodes/{id}/test              latency probe via node
//	POST   /api/egress/kernel/install               download xray kernel
//	PUT    /api/egress/assignments/{siteID}         assign site egress
func (a *App) handleEgress(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/egress"), "/")
	parts := []string{}
	if rest != "" {
		parts = strings.Split(rest, "/")
	}
	switch {
	case len(parts) == 0 && r.Method == http.MethodGet:
		overview, err := a.egressOverview()
		if err != nil {
			a.jsonErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		a.jsonOK(w, overview)
	case len(parts) == 1 && parts[0] == "routes" && r.Method == http.MethodPost:
		a.handleEgressRouteSave(w, r, 0)
	case len(parts) == 2 && parts[0] == "routes" && r.Method == http.MethodPut:
		id, ok := egressPathID(w, a, parts[1])
		if ok {
			a.handleEgressRouteSave(w, r, id)
		}
	case len(parts) == 2 && parts[0] == "routes" && r.Method == http.MethodDelete:
		id, ok := egressPathID(w, a, parts[1])
		if ok {
			a.handleEgressRouteDelete(w, r, id)
		}
	case len(parts) == 3 && parts[0] == "routes" && parts[2] == "test" && r.Method == http.MethodPost:
		id, ok := egressPathID(w, a, parts[1])
		if ok {
			a.handleEgressRouteTest(w, r, id)
		}
	case len(parts) == 2 && parts[0] == "nodes" && parts[1] == "import" && r.Method == http.MethodPost:
		a.handleEgressNodeImport(w, r)
	case len(parts) == 2 && parts[0] == "nodes" && parts[1] == "subscription" && r.Method == http.MethodPost:
		a.handleEgressNodeSubscription(w, r)
	case len(parts) == 2 && parts[0] == "nodes" && parts[1] == "subscription" && r.Method == http.MethodDelete:
		a.handleEgressSubscriptionNodesDelete(w, r)
	case len(parts) == 1 && parts[0] == "subscription-settings" && r.Method == http.MethodPut:
		a.handleEgressSubscriptionSettings(w, r)
	case len(parts) == 1 && parts[0] == "subscriptions" && r.Method == http.MethodPost:
		a.handleEgressSubscriptionCreate(w, r)
	case len(parts) == 2 && parts[0] == "subscriptions" && r.Method == http.MethodPut:
		if id, ok := egressPathID(w, a, parts[1]); ok {
			a.handleEgressSubscriptionUpdate(w, r, id)
		}
	case len(parts) == 2 && parts[0] == "subscriptions" && r.Method == http.MethodDelete:
		if id, ok := egressPathID(w, a, parts[1]); ok {
			a.handleEgressSubscriptionDelete(w, r, id)
		}
	case len(parts) == 3 && parts[0] == "subscriptions" && parts[2] == "enabled" && r.Method == http.MethodPut:
		if id, ok := egressPathID(w, a, parts[1]); ok {
			a.handleEgressSubscriptionEnabled(w, r, id)
		}
	case len(parts) == 1 && parts[0] == "manual-group" && r.Method == http.MethodPut:
		a.handleEgressManualGroupEnabled(w, r)
	case len(parts) == 3 && parts[0] == "subscriptions" && parts[2] == "refresh" && r.Method == http.MethodPost:
		if id, ok := egressPathID(w, a, parts[1]); ok {
			a.handleEgressSubscriptionRefresh(w, r, id)
		}
	case len(parts) == 2 && parts[0] == "nodes" && r.Method == http.MethodPut:
		id, ok := egressPathID(w, a, parts[1])
		if ok {
			a.handleEgressNodeUpdate(w, r, id)
		}
	case len(parts) == 2 && parts[0] == "nodes" && r.Method == http.MethodDelete:
		id, ok := egressPathID(w, a, parts[1])
		if ok {
			a.handleEgressNodeDelete(w, r, id)
		}
	case len(parts) == 3 && parts[0] == "nodes" && parts[2] == "test" && r.Method == http.MethodPost:
		id, ok := egressPathID(w, a, parts[1])
		if ok {
			a.handleEgressNodeTest(w, r, id)
		}
	case len(parts) == 2 && parts[0] == "kernel" && parts[1] == "install" && r.Method == http.MethodPost:
		a.handleEgressKernelInstall(w, r)
	case len(parts) == 2 && parts[0] == "assignments" && r.Method == http.MethodPut:
		id, ok := egressPathID(w, a, parts[1])
		if ok {
			a.handleEgressAssignment(w, r, id)
		}
	case len(parts) == 3 && parts[0] == "assignments" && parts[2] == "media-redirect-relay" && r.Method == http.MethodPut:
		id, ok := egressPathID(w, a, parts[1])
		if ok {
			a.handleSiteMediaRedirectRelay(w, r, id)
		}
	default:
		a.jsonErr(w, http.StatusNotFound, "not found")
	}
}

func egressPathID(w http.ResponseWriter, a *App, raw string) (int64, bool) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		a.jsonErr(w, http.StatusBadRequest, "invalid id")
		return 0, false
	}
	return id, true
}

func (a *App) handleEgressRouteSave(w http.ResponseWriter, r *http.Request, id int64) {
	var req struct {
		Name        string `json:"name"`
		URLTemplate string `json:"url_template"`
		RouteType   string `json:"route_type"`
		Enabled     *bool  `json:"enabled"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		a.jsonErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len([]rune(req.Name)) > 64 {
		a.jsonErr(w, http.StatusBadRequest, "线路名称不能为空（最多 64 个字）")
		return
	}
	allowLegacy := false
	if id != 0 {
		if existing, err := a.db.getEgressRoute(id); err == nil && egressRouteKind(existing.URLTemplate) == egressRouteKindSuffix {
			allowLegacy = true
		}
	}
	template, err := normalizeEgressRouteInput(req.RouteType, req.URLTemplate, allowLegacy)
	if err != nil {
		a.jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	// Duplicate guard: same address or same name as another route is
	// almost always a mistaken re-add / rename; say so instead of
	// silently creating a twin.
	var dupID int64
	var dupName string
	err = a.db.db.QueryRow(
		"SELECT id, name FROM egress_routes WHERE url_template=? AND id<>? ORDER BY id LIMIT 1",
		template, id).Scan(&dupID, &dupName)
	if err == nil {
		a.jsonErr(w, http.StatusConflict, fmt.Sprintf("已有相同地址的线路「%s」，不用重复添加", dupName))
		return
	}
	err = a.db.db.QueryRow(
		"SELECT id, name FROM egress_routes WHERE name=? AND id<>? ORDER BY id LIMIT 1",
		req.Name, id).Scan(&dupID, &dupName)
	if err == nil {
		a.jsonErr(w, http.StatusConflict, fmt.Sprintf("已有同名线路「%s」，请换个名称", dupName))
		return
	}
	a.siteLifecycleMu.Lock()
	defer a.siteLifecycleMu.Unlock()
	if id == 0 {
		res, err := a.db.db.Exec("INSERT INTO egress_routes (name, url_template, enabled) VALUES (?,?,?)",
			req.Name, template, sqliteBool(enabled))
		if err != nil {
			a.jsonErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		id, _ = res.LastInsertId()
	} else {
		if _, err := a.db.getEgressRoute(id); err != nil {
			a.jsonErr(w, http.StatusNotFound, "线路不存在")
			return
		}
		if strings.Contains(template, "{suffix}") {
			var bad int
			if err := a.db.db.QueryRow("SELECT COUNT(*) FROM sites WHERE egress_type='route' AND egress_id=? AND TRIM(path_prefix,'/')=''", id).Scan(&bad); err == nil && bad > 0 {
				a.jsonErr(w, http.StatusBadRequest, "这条线路正被域名站点使用，域名站点不能使用旧版后缀线路，请用固定地址线路")
				return
			}
		}
		if _, err := a.db.db.Exec("UPDATE egress_routes SET name=?, url_template=?, enabled=?, updated_at=CURRENT_TIMESTAMP WHERE id=?",
			req.Name, template, sqliteBool(enabled), id); err != nil {
			a.jsonErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := a.restartEgressSites(egressTypeRoute, id); err != nil {
			a.jsonErr(w, http.StatusBadGateway, "线路已保存，但使用它的站点重启失败："+err.Error())
			return
		}
	}
	route, err := a.db.getEgressRoute(id)
	if err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.jsonOK(w, route)
}

func (a *App) handleEgressRouteDelete(w http.ResponseWriter, r *http.Request, id int64) {
	a.siteLifecycleMu.Lock()
	defer a.siteLifecycleMu.Unlock()
	route, err := a.db.getEgressRoute(id)
	if err != nil {
		a.jsonErr(w, http.StatusNotFound, "线路不存在")
		return
	}
	if route.SiteCount > 0 {
		a.jsonErr(w, http.StatusBadRequest, fmt.Sprintf("还有 %d 个站点在使用这条线路，先把它们改成直连或其他出口再删除", route.SiteCount))
		return
	}
	if _, err := a.db.db.Exec("DELETE FROM egress_routes WHERE id=?", id); err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.jsonOK(w, map[string]bool{"deleted": true})
}

// --- persisted speed-test results (.104): probes run server-side, so
// the last result + time are stored and shown after refresh/page
// switch. mode=host is the route/node itself, mode=chain is the full
// path to a site's upstream (site_id set). ---

type egressTestResult struct {
	EgressType string `json:"egress_type"`
	EgressID   int64  `json:"egress_id"`
	SiteID     int64  `json:"site_id"`
	Mode       string `json:"mode"`
	OK         bool   `json:"ok"`
	LatencyMS  int64  `json:"latency_ms"`
	Error      string `json:"error"`
	TestedAt   string `json:"tested_at"`
}

func (d *DB) listEgressTestResults() ([]egressTestResult, error) {
	rows, err := d.db.Query(`SELECT egress_type, egress_id, site_id, mode, ok, latency_ms, error, tested_at
		FROM egress_test_results ORDER BY tested_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	results := []egressTestResult{}
	for rows.Next() {
		var result egressTestResult
		var ok int
		if err := rows.Scan(&result.EgressType, &result.EgressID, &result.SiteID, &result.Mode,
			&ok, &result.LatencyMS, &result.Error, &result.TestedAt); err != nil {
			return nil, err
		}
		result.OK = ok == 1
		results = append(results, result)
	}
	return results, rows.Err()
}

// saveEgressTestResult records one probe outcome and stamps tested_at
// (UTC RFC3339; the panel formats it in local time) into the response.
func (a *App) saveEgressTestResult(egressType string, egressID, siteID int64, mode string, result map[string]interface{}) {
	testedAt := time.Now().UTC().Format(time.RFC3339)
	result["tested_at"] = testedAt
	ok, _ := result["ok"].(bool)
	var latency int64
	switch value := result["latency_ms"].(type) {
	case int64:
		latency = value
	case int:
		latency = int64(value)
	case float64:
		latency = int64(value)
	}
	errText, _ := result["error"].(string)
	if len(errText) > 300 {
		errText = errText[:300]
	}
	_, _ = a.db.db.Exec(`INSERT INTO egress_test_results (egress_type, egress_id, site_id, mode, ok, latency_ms, error, tested_at)
		VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(egress_type, egress_id, site_id, mode) DO UPDATE SET
			ok=excluded.ok, latency_ms=excluded.latency_ms, error=excluded.error, tested_at=excluded.tested_at`,
		egressType, egressID, siteID, mode, sqliteBool(ok), latency, errText, testedAt)
}

// handleEgressRouteTest has two modes. Host mode (反代线路 page, no site)
// probes only the route service itself: any HTTP answer from the route host
// proves the line is up, no upstream expansion and no site assignment
// needed, so prefix routes are testable directly. Chain mode （站点出口分配
// badge/picker, site_id given) probes the full path through the egress to
// the site's Emby public-info API and reports the real latency.
func (a *App) handleEgressRouteTest(w http.ResponseWriter, r *http.Request, id int64) {
	var req struct {
		Suffix string `json:"suffix"`
		SiteID int64  `json:"site_id"`
		Mode   string `json:"mode"`
	}
	_ = decodeJSONBody(w, r, &req)
	route, err := a.db.getEgressRoute(id)
	if err != nil {
		a.jsonErr(w, http.StatusNotFound, "线路不存在")
		return
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		if req.SiteID > 0 {
			mode = "chain"
		} else {
			mode = "host"
		}
	}
	if mode == "host" {
		origin, err := egressRouteHostOrigin(route.URLTemplate)
		if err != nil {
			a.jsonErr(w, http.StatusBadRequest, err.Error())
			return
		}
		result := probeEgressURLAnyStatus(r.Context(), origin, nil)
		result["mode"] = "host"
		result["url"] = origin
		a.saveEgressTestResult(egressTypeRoute, id, 0, "host", result)
		a.jsonOK(w, result)
		return
	}
	suffix := strings.TrimSpace(req.Suffix)
	targetURL := ""
	sites, _ := a.db.ListSites()
	for _, site := range sites {
		// Picker probes pass the current site so prefix routes expand
		// with that site's upstream even before assignment.
		if req.SiteID > 0 && site.ID == req.SiteID {
			if suffix == "" {
				suffix = site.PathPrefix
			}
			targetURL = site.TargetURL
			break
		}
		if req.SiteID == 0 && site.EgressType == egressTypeRoute && site.EgressID == id {
			if suffix == "" {
				suffix = site.PathPrefix
			}
			targetURL = site.TargetURL
			break
		}
	}
	if strings.Contains(route.URLTemplate, "{upstream}") && targetURL == "" {
		a.jsonErr(w, http.StatusBadRequest, "完整链路测速请在站点出口分配里测")
		return
	}
	base, err := resolveEgressRouteBase(route.URLTemplate, suffix, targetURL)
	if err != nil {
		a.jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	probe := egressRouteRequestURL(base, "/emby/System/Info/Public")
	result := probeEgressURL(r.Context(), probe.String(), nil)
	result["mode"] = "chain"
	result["url"] = probe.String()
	a.saveEgressTestResult(egressTypeRoute, id, req.SiteID, "chain", result)
	a.jsonOK(w, result)
}

// egressRouteHostOrigin is the scheme://host of a route template, used by
// host-mode probes (the route service itself, placeholders stripped).
func egressRouteHostOrigin(template string) (string, error) {
	probe := strings.ReplaceAll(strings.ReplaceAll(template, "{suffix}", "suffix"), "{upstream}", "https://upstream.example.com")
	parsed, err := url.Parse(probe)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("线路地址格式不对")
	}
	return parsed.Scheme + "://" + parsed.Host + "/", nil
}

func probeEgressURL(ctx context.Context, rawURL string, dial func(ctx context.Context, network, address string) (net.Conn, error)) map[string]interface{} {
	return probeEgressURLMode(ctx, rawURL, dial, false)
}

// probeEgressURLAnyStatus treats any HTTP answer as reachable (host-mode
// route probes: a 404 from the route host still proves the line is up).
func probeEgressURLAnyStatus(ctx context.Context, rawURL string, dial func(ctx context.Context, network, address string) (net.Conn, error)) map[string]interface{} {
	return probeEgressURLMode(ctx, rawURL, dial, true)
}

func probeEgressURLMode(ctx context.Context, rawURL string, dial func(ctx context.Context, network, address string) (net.Conn, error), anyStatus bool) map[string]interface{} {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = secureTLSConfig("")
	if dial != nil {
		transport.DialContext = dial
		transport.Proxy = nil
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return map[string]interface{}{"ok": false, "error": err.Error()}
	}
	req.Header.Set("User-Agent", "Meridian egress probe")
	start := time.Now()
	resp, err := client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return map[string]interface{}{"ok": false, "latency_ms": latency, "error": err.Error()}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	return map[string]interface{}{
		"ok":         anyStatus || resp.StatusCode < 500,
		"latency_ms": latency,
		"status":     resp.StatusCode,
	}
}

func (a *App) handleEgressNodeUpdate(w http.ResponseWriter, r *http.Request, id int64) {
	var req struct {
		Name    *string `json:"name"`
		Enabled *bool   `json:"enabled"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		a.jsonErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	a.siteLifecycleMu.Lock()
	defer a.siteLifecycleMu.Unlock()
	node, err := a.db.getEgressNode(id, false)
	if err != nil {
		a.jsonErr(w, http.StatusNotFound, "节点不存在")
		return
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" || len([]rune(name)) > 128 {
			a.jsonErr(w, http.StatusBadRequest, "节点名称不能为空（最多 128 个字）")
			return
		}
		node.Name = name
	}
	if req.Enabled != nil {
		node.Enabled = *req.Enabled
	}
	if _, err := a.db.db.Exec("UPDATE egress_nodes SET name=?, enabled=?, updated_at=CURRENT_TIMESTAMP WHERE id=?",
		node.Name, sqliteBool(node.Enabled), id); err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := a.restartEgressSites(egressTypeNode, id); err != nil {
		a.jsonErr(w, http.StatusBadGateway, "节点已保存，但使用它的站点重启失败："+err.Error())
		return
	}
	updated, err := a.db.getEgressNode(id, false)
	if err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.jsonOK(w, updated)
}

func (a *App) handleEgressNodeDelete(w http.ResponseWriter, r *http.Request, id int64) {
	a.siteLifecycleMu.Lock()
	defer a.siteLifecycleMu.Unlock()
	node, err := a.db.getEgressNode(id, false)
	if err != nil {
		a.jsonErr(w, http.StatusNotFound, "节点不存在")
		return
	}
	if node.SiteCount > 0 {
		a.jsonErr(w, http.StatusBadRequest, fmt.Sprintf("还有 %d 个站点在使用这个节点，先把它们改成直连或其他出口再删除", node.SiteCount))
		return
	}
	if _, err := a.db.db.Exec("DELETE FROM egress_nodes WHERE id=?", id); err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	stopEgressKernelNode(id)
	removeEgressKernelNodeConfig(a.db, id)
	a.jsonOK(w, map[string]bool{"deleted": true})
}

// handleEgressSubscriptionNodesDelete deletes every subscription-sourced
// node in one action. Nodes assigned to sites are protected (skipped and
// reported); manual nodes are untouched.
func (a *App) handleEgressSubscriptionNodesDelete(w http.ResponseWriter, r *http.Request) {
	a.siteLifecycleMu.Lock()
	defer a.siteLifecycleMu.Unlock()
	nodes, err := a.db.listEgressNodes()
	if err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	deleted := 0
	skipped := []string{}
	for _, node := range nodes {
		if node.Source != "subscription" {
			continue
		}
		if node.SiteCount > 0 {
			skipped = append(skipped, node.Name)
			continue
		}
		if _, err := a.db.db.Exec("DELETE FROM egress_nodes WHERE id=? AND source='subscription'", node.ID); err != nil {
			a.jsonErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		stopEgressKernelNode(node.ID)
		removeEgressKernelNodeConfig(a.db, node.ID)
		deleted++
	}
	a.jsonOK(w, map[string]interface{}{"deleted": deleted, "skipped_in_use": skipped})
}

// handleEgressNodeTest mirrors the route test modes: without a site it
// probes through the node to a neutral endpoint (the node itself); with
// site_id （站点出口分配 badge/picker) it probes the full chain through the
// node to that site's Emby public-info API.
func (a *App) handleEgressNodeTest(w http.ResponseWriter, r *http.Request, id int64) {
	var req struct {
		SiteID int64  `json:"site_id"`
		Mode   string `json:"mode"`
	}
	_ = decodeJSONBody(w, r, &req)
	node, err := a.db.getEgressNode(id, true)
	if err != nil {
		a.jsonErr(w, http.StatusNotFound, "节点不存在")
		return
	}
	dial, err := egressNodeDialer(a.db, *node)
	if err != nil {
		result := map[string]interface{}{"ok": false, "error": err.Error()}
		mode := "host"
		if req.SiteID > 0 {
			mode = "chain"
		}
		result["mode"] = mode
		a.saveEgressTestResult(egressTypeNode, id, req.SiteID, mode, result)
		a.jsonOK(w, result)
		return
	}
	if req.SiteID > 0 {
		site, err := a.db.GetSite(req.SiteID)
		if err != nil {
			a.jsonErr(w, http.StatusNotFound, "站点不存在")
			return
		}
		target, err := normalizeTargetURL(site.TargetURL)
		if err != nil {
			a.jsonErr(w, http.StatusBadRequest, "站点上游地址无效")
			return
		}
		suffix := "emby/System/Info/Public"
		if strings.HasSuffix(strings.TrimSuffix(target.Path, "/"), "/emby") {
			suffix = "System/Info/Public"
		}
		probeURLs := buildProbeURLs(target, []string{suffix})
		result := probeEgressURL(r.Context(), probeURLs[0], dial)
		result["mode"] = "chain"
		result["url"] = probeURLs[0]
		a.saveEgressTestResult(egressTypeNode, id, req.SiteID, "chain", result)
		a.jsonOK(w, result)
		return
	}
	result := probeEgressURL(r.Context(), "https://cp.cloudflare.com/generate_204", dial)
	result["mode"] = "host"
	a.saveEgressTestResult(egressTypeNode, id, 0, "host", result)
	a.jsonOK(w, result)
}

func (a *App) handleEgressAssignment(w http.ResponseWriter, r *http.Request, siteID int64) {
	var req struct {
		EgressType string `json:"egress_type"`
		EgressID   int64  `json:"egress_id"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		a.jsonErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	egressType, egressID, err := normalizeEgressSelection(req.EgressType, req.EgressID)
	if err != nil {
		a.jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	a.siteLifecycleMu.Lock()
	defer a.siteLifecycleMu.Unlock()
	site, err := a.db.GetSite(siteID)
	if err != nil {
		a.jsonErr(w, http.StatusNotFound, "站点不存在")
		return
	}
	if err := a.db.validateEgressAssignment(egressType, egressID, site.PathPrefix); err != nil {
		a.jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if egressType == egressTypeNode && !(site.EgressType == egressTypeNode && site.EgressID == egressID) {
		if node, err := a.db.getEgressNode(egressID, false); err == nil && !a.db.egressNodeGroupEnabled(*node) {
			a.jsonErr(w, http.StatusBadRequest, "这个节点所在的分组已关闭，先打开分组开关再选择")
			return
		}
	}
	site.EgressType = egressType
	site.EgressID = egressID
	if err := a.db.UpdateSiteRecord(*site); err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if site.Enabled {
		if err := a.pm.StartSite(*site); err != nil {
			_ = a.pm.StopSite(site.ID)
			a.jsonErr(w, http.StatusBadGateway, "分配已保存，但站点重启失败（已停站，不会直连回源）："+err.Error())
			return
		}
	}
	overview, err := a.egressOverview()
	if err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.jsonOK(w, overview)
}

// handleSiteMediaRedirectRelay toggles one site's 媒体302经VPS中转.
// Per-site on purpose: sites sharing a route choose independently.
func (a *App) handleSiteMediaRedirectRelay(w http.ResponseWriter, r *http.Request, siteID int64) {
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil || req.Enabled == nil {
		a.jsonErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	a.siteLifecycleMu.Lock()
	defer a.siteLifecycleMu.Unlock()
	site, err := a.db.GetSite(siteID)
	if err != nil {
		a.jsonErr(w, http.StatusNotFound, "站点不存在")
		return
	}
	if *req.Enabled && site.EgressType != egressTypeRoute {
		a.jsonErr(w, http.StatusBadRequest, "媒体302经VPS中转仅反代线路可用")
		return
	}
	site.MediaRedirectRelay = *req.Enabled
	if err := a.db.UpdateSiteRecord(*site); err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if site.Enabled {
		if err := a.pm.StartSite(*site); err != nil {
			_ = a.pm.StopSite(site.ID)
			a.jsonErr(w, http.StatusBadGateway, "开关已保存，但站点重启失败（已停站，不会直连回源）："+err.Error())
			return
		}
	}
	overview, err := a.egressOverview()
	if err != nil {
		a.jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.jsonOK(w, overview)
}

// dynamicTransportFactoryForEgress returns the dynamic-discovery transport
// factory for a site. Node-egress sites dial discovered authorities through
// the node as well (the pinned IP is handed to the node, so DNS validation
// still happens locally); route/direct sites keep the manager default.
func dynamicTransportFactoryForEgress(pm *ProxyManager, egress *resolvedEgress) dynamicTransportFactory {
	if egress.isNode() {
		nodeDial := egress.dial
		return func(target *url.URL, pinnedIPs []net.IP, selfTargets *dynamicSelfTargetPolicy) (*http.Transport, error) {
			return newDynamicTransportWithDialer(target, pinnedIPs, nodeDial, selfTargets)
		}
	}
	return pm.dynamicTransportFactory
}
