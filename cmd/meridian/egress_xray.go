package main

// Managed xray kernel for egress nodes whose protocol Meridian does not
// speak natively (ss/vmess/vless/trojan/hysteria2). The kernel is NOT
// bundled: the panel downloads it on demand from the official Xray-core
// GitHub releases (SHA256 verified against the release .dgst file), or uses
// an xray already on PATH. Each node in use gets one xray process exposing
// a loopback SOCKS5 inbound; generated configs live under the data
// directory with 0600 permissions because they contain node credentials.

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

func egressDataDir(db *DB) string {
	if db != nil && db.path != "" && db.path != ":memory:" && !strings.HasPrefix(db.path, "file:") {
		return filepath.Join(filepath.Dir(db.path), "egress")
	}
	return filepath.Join(os.TempDir(), "meridian-egress")
}

func findEgressKernel(db *DB) (path string, managed bool) {
	if override := strings.TrimSpace(os.Getenv("MERIDIAN_XRAY_PATH")); override != "" {
		if info, err := os.Stat(override); err == nil && !info.IsDir() {
			return override, false
		}
	}
	managedPath := filepath.Join(egressDataDir(db), "bin", "xray")
	if info, err := os.Stat(managedPath); err == nil && !info.IsDir() {
		return managedPath, true
	}
	if found, err := exec.LookPath("xray"); err == nil {
		return found, false
	}
	return "", false
}

func egressKernelVersion(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version").Output()
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	return line
}

var egressKernelInstallMu sync.Mutex
var egressKernelInstalling bool
var egressKernelInstallError string

func egressKernelStatus(db *DB) map[string]interface{} {
	path, managed := findEgressKernel(db)
	egressKernelInstallMu.Lock()
	installing, installError := egressKernelInstalling, egressKernelInstallError
	egressKernelInstallMu.Unlock()
	status := map[string]interface{}{
		"installed":     path != "",
		"managed":       managed,
		"version":       "",
		"installing":    installing,
		"install_error": installError,
	}
	if path != "" {
		status["version"] = egressKernelVersion(path)
	}
	return status
}

func xrayReleaseAsset() (string, error) {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "linux/amd64":
		return "Xray-linux-64.zip", nil
	case "linux/arm64":
		return "Xray-linux-arm64-v8a.zip", nil
	case "linux/arm":
		return "Xray-linux-arm32-v7a.zip", nil
	case "darwin/amd64":
		return "Xray-macos-64.zip", nil
	case "darwin/arm64":
		return "Xray-macos-arm64-v8a.zip", nil
	case "windows/amd64":
		return "Xray-windows-64.zip", nil
	default:
		return "", fmt.Errorf("当前平台 %s/%s 没有官方 xray 内核包", runtime.GOOS, runtime.GOARCH)
	}
}

// installEgressKernel downloads the latest official Xray-core release,
// verifies its SHA256 against the published .dgst file, and installs the
// binary under the data directory. Nothing is bundled in the repo.
func installEgressKernel(ctx context.Context, db *DB) (string, error) {
	asset, err := xrayReleaseAsset()
	if err != nil {
		return "", err
	}
	client := &http.Client{Timeout: 300 * time.Second}
	// Resolve the latest tag via the releases/latest redirect instead of
	// api.github.com: the unauthenticated API is rate-limited per IP and
	// shared VPS egress IPs hit that limit easily.
	tag, err := latestXrayTag(ctx, client)
	if err != nil {
		return "", err
	}
	zipURL := "https://github.com/XTLS/Xray-core/releases/download/" + tag + "/" + asset
	dgstURL := zipURL + ".dgst"
	download := func(rawURL string, limit int64) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "Meridian/"+appVersion)
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil {
			return nil, err
		}
		if int64(len(body)) > limit {
			return nil, fmt.Errorf("文件过大")
		}
		return body, nil
	}
	zipBytes, err := download(zipURL, 128<<20)
	if err != nil {
		return "", fmt.Errorf("下载 xray 内核失败：%w", err)
	}
	if dgstURL == "" {
		return "", fmt.Errorf("xray %s 没有 SHA256 校验文件，已放弃安装", tag)
	}
	dgst, err := download(dgstURL, 64<<10)
	if err != nil {
		return "", fmt.Errorf("下载 xray 校验文件失败：%w", err)
	}
	expected := ""
	for _, line := range strings.Split(string(dgst), "\n") {
		// The published .dgst uses "SHA2-256= <hex>" (older releases used
		// "SHA256="); accept both.
		upper := strings.ToUpper(strings.TrimSpace(line))
		if strings.HasPrefix(upper, "SHA2-256=") || strings.HasPrefix(upper, "SHA256=") {
			expected = strings.ToLower(strings.TrimSpace(strings.SplitN(line, "=", 2)[1]))
		}
	}
	if expected == "" {
		return "", fmt.Errorf("xray 校验文件里没有 SHA256，已放弃安装")
	}
	sum := sha256.Sum256(zipBytes)
	if hex.EncodeToString(sum[:]) != expected {
		return "", fmt.Errorf("xray 内核 SHA256 校验失败，已放弃安装")
	}
	archive, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return "", fmt.Errorf("解压 xray 内核失败：%w", err)
	}
	var binary []byte
	for _, file := range archive.File {
		base := filepath.Base(file.Name)
		if base == "xray" || base == "xray.exe" {
			reader, err := file.Open()
			if err != nil {
				return "", err
			}
			binary, err = io.ReadAll(io.LimitReader(reader, 256<<20))
			reader.Close()
			if err != nil {
				return "", err
			}
			break
		}
	}
	if len(binary) == 0 {
		return "", fmt.Errorf("xray 安装包里没有 xray 程序")
	}
	binDir := filepath.Join(egressDataDir(db), "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		return "", err
	}
	target := filepath.Join(binDir, "xray")
	temporary := target + ".tmp"
	if err := os.WriteFile(temporary, binary, 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(temporary, target); err != nil {
		_ = os.Remove(temporary)
		return "", err
	}
	version := egressKernelVersion(target)
	if version == "" {
		return "", fmt.Errorf("xray 内核已下载但无法运行（架构可能不匹配）")
	}
	log.Printf("egress kernel installed: %s", version)
	return version, nil
}

func latestXrayTag(ctx context.Context, client *http.Client) (string, error) {
	noFollow := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://github.com/XTLS/Xray-core/releases/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Meridian/"+appVersion)
	resp, err := noFollow.Do(req)
	if err != nil {
		return "", fmt.Errorf("查询 xray 最新版本失败：%w", err)
	}
	defer resp.Body.Close()
	location := resp.Header.Get("Location")
	idx := strings.LastIndex(location, "/tag/")
	if idx < 0 {
		return "", fmt.Errorf("查询 xray 最新版本失败：HTTP %d", resp.StatusCode)
	}
	tag := strings.TrimSpace(location[idx+len("/tag/"):])
	if tag == "" || strings.Contains(tag, "/") {
		return "", fmt.Errorf("查询 xray 最新版本失败：无法解析版本号")
	}
	_ = client
	return tag, nil
}

// handleEgressKernelInstall starts the download in the background and
// returns immediately: the panel is often behind Cloudflare, whose ~100s
// proxy timeout kills a synchronous download of this size with a non-JSON
// 524 (the panel then only shows "Request failed"). The frontend polls
// the egress overview kernel status until installed/install_error.
func (a *App) handleEgressKernelInstall(w http.ResponseWriter, r *http.Request) {
	if path, _ := findEgressKernel(a.db); path != "" {
		a.jsonOK(w, map[string]interface{}{"installed": true, "version": egressKernelVersion(path)})
		return
	}
	egressKernelInstallMu.Lock()
	if egressKernelInstalling {
		egressKernelInstallMu.Unlock()
		a.jsonResponse(w, http.StatusAccepted, map[string]interface{}{"installing": true})
		return
	}
	egressKernelInstalling = true
	egressKernelInstallError = ""
	egressKernelInstallMu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		_, err := installEgressKernel(ctx, a.db)
		egressKernelInstallMu.Lock()
		egressKernelInstalling = false
		if err != nil {
			egressKernelInstallError = err.Error()
			log.Printf("egress kernel install failed: %v", err)
		}
		egressKernelInstallMu.Unlock()
		if err != nil {
			return
		}
		// Sites that were failing for lack of a kernel should recover now.
		sites, _ := a.db.ListSites()
		for _, site := range sites {
			if site.Enabled && site.EgressType == egressTypeNode {
				if err := a.pm.StartSite(site); err != nil {
					log.Printf("[%s] restart after kernel install failed: %v", site.Name, err)
				}
			}
		}
	}()
	a.jsonResponse(w, http.StatusAccepted, map[string]interface{}{"installing": true})
}

// --- xray config generation ---

// legacy selects the pre-26 xray config shape (settings.servers/vnext and
// allowInsecure). Current kernels use flat settings and reject
// allowInsecure; ensureEgressKernelNode tries the current shape first and
// falls back to legacy for older system-installed kernels.
func xrayStreamSettings(config egressNodeConfig, legacy bool) map[string]interface{} {
	stream := map[string]interface{}{}
	network := normalizeEgressNetwork(config.Network)
	if config.Protocol == "hysteria2" {
		network = "hysteria"
	}
	stream["network"] = network
	security := strings.ToLower(config.Security)
	if security == "" {
		security = "none"
	}
	if (config.Protocol == "hysteria2" || config.Protocol == "trojan") && security == "none" {
		// Both protocols are TLS-only; a link that omits the flag still
		// means TLS.
		security = "tls"
	}
	stream["security"] = security
	serverName := config.SNI
	if serverName == "" {
		serverName = config.Host
	}
	if serverName == "" {
		serverName = config.Server
	}
	switch security {
	case "tls":
		tlsSettings := map[string]interface{}{
			"serverName": serverName,
		}
		if legacy {
			tlsSettings["allowInsecure"] = config.AllowInsecure
		} else {
			// Xray >= 26 removed allowInsecure (no skip-verify anymore);
			// certificate pinning / verify-by-name are the replacements.
			if pin := normalizeCertPin(config.PinnedCertSHA256); pin != "" {
				tlsSettings["pinnedPeerCertSha256"] = pin
			}
			if config.VerifyCertName != "" {
				tlsSettings["verifyPeerCertByName"] = config.VerifyCertName
			} else if config.AllowInsecure && config.PinnedCertSHA256 == "" {
				tlsSettings["verifyPeerCertByName"] = serverName
			}
		}
		if config.Fingerprint != "" {
			tlsSettings["fingerprint"] = config.Fingerprint
		}
		if network == "ws" || network == "httpupgrade" {
			// WebSocket upgrade only works over HTTP/1.1; a link that
			// advertises h2 first (alpn=h2,http/1.1) gets h2 negotiated
			// and the upgrade is reset. Local clients force http/1.1
			// for ws, so do the same here.
			tlsSettings["alpn"] = []string{"http/1.1"}
		} else if config.ALPN != "" {
			tlsSettings["alpn"] = strings.Split(config.ALPN, ",")
		} else if config.Protocol == "hysteria2" {
			tlsSettings["alpn"] = []string{"h3"}
		}
		stream["tlsSettings"] = tlsSettings
	case "reality":
		reality := map[string]interface{}{
			"serverName": serverName,
			"publicKey":  config.PublicKey,
			"shortId":    config.ShortID,
		}
		if config.Fingerprint != "" {
			reality["fingerprint"] = config.Fingerprint
		} else {
			reality["fingerprint"] = "chrome"
		}
		stream["realitySettings"] = reality
	}
	switch network {
	case "ws":
		ws := map[string]interface{}{"path": config.Path}
		if config.Path == "" {
			ws["path"] = "/"
		}
		if config.Host != "" {
			ws["headers"] = map[string]interface{}{"Host": config.Host}
		}
		stream["wsSettings"] = ws
	case "grpc":
		stream["grpcSettings"] = map[string]interface{}{"serviceName": config.ServiceName}
	case "httpupgrade":
		stream["httpupgradeSettings"] = map[string]interface{}{"path": config.Path, "host": config.Host}
	case "xhttp":
		stream["xhttpSettings"] = map[string]interface{}{"path": config.Path, "host": config.Host, "mode": "auto"}
	case "hysteria":
		stream["hysteriaSettings"] = map[string]interface{}{"version": 2, "auth": config.Password}
		if config.Obfs == "salamander" && config.ObfsPassword != "" {
			stream["finalmask"] = map[string]interface{}{
				"udp": []map[string]interface{}{
					{"type": "salamander", "settings": map[string]interface{}{"password": config.ObfsPassword}},
				},
			}
		}
	}
	return stream
}

func xrayOutbound(config egressNodeConfig, legacy bool) (map[string]interface{}, error) {
	stream := func() map[string]interface{} { return xrayStreamSettings(config, legacy) }
	switch config.Protocol {
	case "ss":
		if legacy {
			return map[string]interface{}{
				"tag": "proxy", "protocol": "shadowsocks",
				"settings": map[string]interface{}{"servers": []map[string]interface{}{{
					"address": config.Server, "port": config.Port,
					"method": config.Method, "password": config.Password,
				}}},
			}, nil
		}
		return map[string]interface{}{
			"tag": "proxy", "protocol": "shadowsocks",
			"settings": map[string]interface{}{
				"address": config.Server, "port": config.Port,
				"method": config.Method, "password": config.Password,
			},
		}, nil
	case "vmess":
		security := config.Method
		if security == "" {
			security = "auto"
		}
		if legacy {
			return map[string]interface{}{
				"tag": "proxy", "protocol": "vmess",
				"settings": map[string]interface{}{"vnext": []map[string]interface{}{{
					"address": config.Server, "port": config.Port,
					"users": []map[string]interface{}{{
						"id": config.UUID, "alterId": config.AlterID, "security": security,
					}},
				}}},
				"streamSettings": stream(),
			}, nil
		}
		return map[string]interface{}{
			"tag": "proxy", "protocol": "vmess",
			"settings": map[string]interface{}{
				"address": config.Server, "port": config.Port,
				"id": config.UUID, "alterId": config.AlterID, "security": security,
			},
			"streamSettings": stream(),
		}, nil
	case "vless":
		if legacy {
			user := map[string]interface{}{"id": config.UUID, "encryption": "none"}
			if config.Flow != "" {
				user["flow"] = config.Flow
			}
			return map[string]interface{}{
				"tag": "proxy", "protocol": "vless",
				"settings": map[string]interface{}{"vnext": []map[string]interface{}{{
					"address": config.Server, "port": config.Port,
					"users": []map[string]interface{}{user},
				}}},
				"streamSettings": stream(),
			}, nil
		}
		settings := map[string]interface{}{
			"address": config.Server, "port": config.Port,
			"id": config.UUID, "encryption": "none",
		}
		if config.Flow != "" {
			settings["flow"] = config.Flow
		}
		return map[string]interface{}{
			"tag": "proxy", "protocol": "vless",
			"settings":       settings,
			"streamSettings": stream(),
		}, nil
	case "trojan":
		if legacy {
			return map[string]interface{}{
				"tag": "proxy", "protocol": "trojan",
				"settings": map[string]interface{}{"servers": []map[string]interface{}{{
					"address": config.Server, "port": config.Port, "password": config.Password,
				}}},
				"streamSettings": stream(),
			}, nil
		}
		return map[string]interface{}{
			"tag": "proxy", "protocol": "trojan",
			"settings": map[string]interface{}{
				"address": config.Server, "port": config.Port, "password": config.Password,
			},
			"streamSettings": stream(),
		}, nil
	case "hysteria2":
		return map[string]interface{}{
			"tag": "proxy", "protocol": "hysteria",
			"settings": map[string]interface{}{
				"version": 2, "address": config.Server, "port": config.Port,
			},
			"streamSettings": stream(),
		}, nil
	default:
		return nil, fmt.Errorf("协议 %s 不需要内核", config.Protocol)
	}
}

// normalizeCertPin converts a certificate SHA256 pin from link forms
// (hex, colon-separated hex, or base64) to the lowercase hex xray wants.
func normalizeCertPin(pin string) string {
	pin = strings.TrimSpace(pin)
	if pin == "" {
		return ""
	}
	compact := strings.NewReplacer(":", "", " ", "", "-", "").Replace(pin)
	if len(compact) == 64 {
		if _, err := hex.DecodeString(compact); err == nil {
			return strings.ToLower(compact)
		}
	}
	if decoded, err := decodeBase64Loose(pin); err == nil && len(decoded) == 32 {
		return hex.EncodeToString(decoded)
	}
	return ""
}

func xrayNodeConfigJSON(config egressNodeConfig, socksPort int, legacy bool) ([]byte, error) {
	outbound, err := xrayOutbound(config, legacy)
	if err != nil {
		return nil, err
	}
	document := map[string]interface{}{
		"log": map[string]interface{}{"loglevel": "warning"},
		"inbounds": []map[string]interface{}{{
			"tag": "socks-in", "listen": "127.0.0.1", "port": socksPort,
			"protocol": "socks",
			"settings": map[string]interface{}{"auth": "noauth", "udp": false},
		}},
		"outbounds": []map[string]interface{}{outbound},
	}
	return json.Marshal(document)
}

// --- kernel process management ---

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	// Keep only the tail; a chatty kernel must not grow memory forever.
	if b.buf.Len() > 64<<10 {
		b.buf.Next(b.buf.Len() - (32 << 10))
	}
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type egressKernelProcess struct {
	cmd        *exec.Cmd
	port       int
	configHash string
	done       chan struct{}
	stderr     *lockedBuffer
}

var egressKernelMu sync.Mutex
var egressKernelProcesses = map[int64]*egressKernelProcess{}

func freeLoopbackPort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

// ensureEgressKernelNode makes sure an xray process for this node is running
// and returns its loopback SOCKS5 address.
func ensureEgressKernelNode(db *DB, node egressNode, config egressNodeConfig) (string, error) {
	kernelPath, _ := findEgressKernel(db)
	if kernelPath == "" {
		return "", fmt.Errorf("节点「%s」是 %s 协议，需要 xray 内核：请在「出口线路」页点「安装 xray 内核」", node.Name, config.Protocol)
	}
	encodedConfig, _ := json.Marshal(config)
	hashSum := sha256.Sum256(append(encodedConfig, kernelPath...))
	configHash := hex.EncodeToString(hashSum[:])

	egressKernelMu.Lock()
	defer egressKernelMu.Unlock()
	if existing, ok := egressKernelProcesses[node.ID]; ok && existing.configHash == configHash {
		select {
		case <-existing.done:
			delete(egressKernelProcesses, node.ID)
		default:
			return net.JoinHostPort("127.0.0.1", strconv.Itoa(existing.port)), nil
		}
	}
	if existing, ok := egressKernelProcesses[node.ID]; ok {
		stopKernelProcess(existing)
		delete(egressKernelProcesses, node.ID)
	}

	port, err := freeLoopbackPort()
	if err != nil {
		return "", err
	}
	runDir := filepath.Join(egressDataDir(db), "run")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		return "", err
	}
	configPath := filepath.Join(runDir, fmt.Sprintf("node-%d.json", node.ID))
	// Validate before starting so a bad node fails with xray's own message.
	// Current kernels want flat settings; older system kernels want the
	// legacy shape, so try both.
	var firstTestOut []byte
	validated := false
	for _, legacy := range []bool{false, true} {
		configJSON, err := xrayNodeConfigJSON(config, port, legacy)
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(configPath, configJSON, 0o600); err != nil {
			return "", err
		}
		testCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		testOut, testErr := exec.CommandContext(testCtx, kernelPath, "run", "-test", "-c", configPath).CombinedOutput()
		cancel()
		if testErr == nil {
			validated = true
			break
		}
		if firstTestOut == nil {
			firstTestOut = testOut
		}
	}
	if !validated {
		return "", fmt.Errorf("xray 无法使用节点「%s」：%s", node.Name, sanitizeKernelOutput(string(firstTestOut), config))
	}
	stderr := &lockedBuffer{}
	cmd := exec.Command(kernelPath, "run", "-c", configPath)
	cmd.Stdout = stderr
	cmd.Stderr = stderr
	applyKernelPdeathsig(cmd)
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("启动 xray 内核失败：%w", err)
	}
	process := &egressKernelProcess{cmd: cmd, port: port, configHash: configHash, done: make(chan struct{}), stderr: stderr}
	go func() {
		_ = cmd.Wait()
		close(process.done)
	}()
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	deadline := time.Now().Add(5 * time.Second)
	for {
		select {
		case <-process.done:
			return "", fmt.Errorf("xray 内核启动后退出（节点「%s」）：%s", node.Name, sanitizeKernelOutput(stderr.String(), config))
		default:
		}
		conn, err := net.DialTimeout("tcp", address, 300*time.Millisecond)
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			stopKernelProcess(process)
			return "", fmt.Errorf("xray 内核启动超时（节点「%s」）", node.Name)
		}
		time.Sleep(100 * time.Millisecond)
	}
	egressKernelProcesses[node.ID] = process
	log.Printf("egress kernel node %d (%s %s) listening on %s", node.ID, config.Protocol, node.Name, address)
	return address, nil
}

func stopKernelProcess(process *egressKernelProcess) {
	if process == nil || process.cmd == nil || process.cmd.Process == nil {
		return
	}
	_ = process.cmd.Process.Kill()
	select {
	case <-process.done:
	case <-time.After(3 * time.Second):
	}
}

func stopEgressKernelNode(nodeID int64) {
	egressKernelMu.Lock()
	defer egressKernelMu.Unlock()
	if process, ok := egressKernelProcesses[nodeID]; ok {
		stopKernelProcess(process)
		delete(egressKernelProcesses, nodeID)
	}
}

// sanitizeKernelOutput strips node secrets from kernel diagnostics before
// they reach logs or API responses.
func sanitizeKernelOutput(output string, config egressNodeConfig) string {
	for _, secret := range []string{config.Password, config.UUID, config.ObfsPassword, config.PublicKey} {
		if secret != "" {
			output = strings.ReplaceAll(output, secret, "***")
		}
	}
	lines := []string{}
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		// Deprecation warnings/info bury the real failure line.
		if trimmed == "" || strings.Contains(trimmed, "[Warning]") || strings.Contains(trimmed, "[Info]") {
			continue
		}
		lines = append(lines, trimmed)
	}
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	joined := strings.Join(lines, " ")
	if len(joined) > 400 {
		joined = joined[:400]
	}
	if joined == "" {
		joined = "无详细输出"
	}
	return joined
}

func removeEgressKernelNodeConfig(db *DB, nodeID int64) {
	_ = os.Remove(filepath.Join(egressDataDir(db), "run", fmt.Sprintf("node-%d.json", nodeID)))
}
