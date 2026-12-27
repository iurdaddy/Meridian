package main

// Integration test against a real xray kernel: for each kernel protocol it
// starts a local xray server inbound, then dials an HTTP upstream through
// Meridian's generated client config (ensureEgressKernelNode + socks5Dial).
// Skipped unless MERIDIAN_XRAY_PATH points at an xray binary.

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeTestCertificate(t *testing.T, dir string) (certFile, keyFile, pinSHA256 string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certFile = filepath.Join(dir, "cert.pem")
	keyFile = filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(der)
	return certFile, keyFile, hex.EncodeToString(sum[:])
}

func startTestXrayServer(t *testing.T, kernelPath string, inbound map[string]interface{}) {
	t.Helper()
	document := map[string]interface{}{
		"log":      map[string]interface{}{"loglevel": "warning"},
		"inbounds": []map[string]interface{}{inbound},
		"outbounds": []map[string]interface{}{{
			"tag": "direct", "protocol": "freedom",
			// Xray >= 26 blocks private targets from proxy inbounds by
			// default; the test upstream is on loopback.
			"settings": map[string]interface{}{"firewall": []map[string]interface{}{
				{"action": "allow", "ip": []string{"127.0.0.1"}},
			}},
		}},
	}
	encoded, _ := json.Marshal(document)
	configPath := filepath.Join(t.TempDir(), "server.json")
	if err := os.WriteFile(configPath, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(kernelPath, "run", "-test", "-c", configPath).CombinedOutput(); err != nil {
		t.Fatalf("xray server config invalid: %v\n%s", err, out)
	}
	cmd := exec.Command(kernelPath, "run", "-c", configPath)
	serverLog := &strings.Builder{}
	cmd.Stdout = serverLog
	cmd.Stderr = serverLog
	t.Cleanup(func() { t.Logf("xray server log:\n%s", serverLog.String()) })
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	port := inbound["port"].(int)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 300*time.Millisecond)
		if err == nil {
			conn.Close()
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	// UDP-only inbounds (hysteria2) never accept TCP; give them a moment.
	time.Sleep(500 * time.Millisecond)
}

func TestEgressKernelProtocolsIntegration(t *testing.T) {
	kernelPath := os.Getenv("MERIDIAN_XRAY_PATH")
	if kernelPath == "" {
		t.Skip("MERIDIAN_XRAY_PATH not set")
	}
	app := newTestApp(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("kernel-ok"))
	}))
	defer upstream.Close()
	upstreamAddr := strings.TrimPrefix(upstream.URL, "http://")
	certFile, keyFile, certPin := writeTestCertificate(t, t.TempDir())
	tlsInbound := func() map[string]interface{} {
		return map[string]interface{}{
			"network": "tcp", "security": "tls",
			"tlsSettings": map[string]interface{}{
				"certificates": []map[string]interface{}{{"certificateFile": certFile, "keyFile": keyFile}},
			},
		}
	}
	uuid := "11111111-2222-3333-4444-555555555555"

	// Reality keypair from the kernel itself.
	realityOut, err := exec.Command(kernelPath, "x25519").CombinedOutput()
	if err != nil {
		t.Fatalf("xray x25519: %v", err)
	}
	var realityPrivate, realityPublic string
	for _, line := range strings.Split(string(realityOut), "\n") {
		if strings.Contains(line, "Private") {
			realityPrivate = strings.TrimSpace(strings.SplitN(line, ":", 2)[1])
		}
		if strings.Contains(line, "Public") {
			realityPublic = strings.TrimSpace(strings.SplitN(line, ":", 2)[1])
		}
	}
	if realityPrivate == "" || realityPublic == "" {
		t.Fatalf("xray x25519 output unparsable: %s", realityOut)
	}

	nodeID := int64(100)
	run := func(name string, inbound map[string]interface{}, config egressNodeConfig) {
		t.Run(name, func(t *testing.T) {
			if config.Protocol == "hysteria2" {
				// Some sandboxes forbid UDP send entirely (EPERM even on
				// loopback); the generated config is still validated by
				// `xray run -test` inside ensureEgressKernelNode, but no
				// QUIC handshake can happen here.
				probe, err := net.ListenPacket("udp", "127.0.0.1:0")
				if err == nil {
					_, err = probe.WriteTo([]byte{0}, &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 9})
					probe.Close()
				}
				if err != nil {
					t.Skipf("UDP send unavailable in this environment: %v", err)
				}
			}
			startTestXrayServer(t, kernelPath, inbound)
			nodeID++
			node := egressNode{ID: nodeID, Name: name, Protocol: config.Protocol}
			localAddr, err := ensureEgressKernelNode(app.db, node, config)
			if err != nil {
				t.Fatalf("ensure kernel node: %v", err)
			}
			defer stopEgressKernelNode(nodeID)
			conn, err := socks5Dial(context.Background(), localAddr, "", "", upstreamAddr)
			if err != nil {
				t.Fatalf("dial through %s node: %v", name, err)
			}
			defer conn.Close()
			fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", upstreamAddr)
			_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
			body, _ := io.ReadAll(conn)
			if process := egressKernelProcesses[nodeID]; process != nil {
				t.Logf("xray client log:\n%s", process.stderr.String())
			}
			if !strings.Contains(string(body), "kernel-ok") {
				t.Fatalf("%s response = %s", name, body)
			}
		})
	}

	ssPort := freePort(t)
	releasePort(ssPort)
	run("ss", map[string]interface{}{
		"listen": "127.0.0.1", "port": ssPort, "protocol": "shadowsocks",
		"settings": map[string]interface{}{"method": "aes-256-gcm", "password": "ss-secret", "network": "tcp"},
	}, egressNodeConfig{Protocol: "ss", Server: "127.0.0.1", Port: ssPort, Method: "aes-256-gcm", Password: "ss-secret"})

	vmessPort := freePort(t)
	releasePort(vmessPort)
	vmessStream := tlsInbound()
	vmessStream["network"] = "ws"
	vmessStream["wsSettings"] = map[string]interface{}{"path": "/ws"}
	run("vmess-ws-tls", map[string]interface{}{
		"listen": "127.0.0.1", "port": vmessPort, "protocol": "vmess",
		"settings":       map[string]interface{}{"clients": []map[string]interface{}{{"id": uuid, "alterId": 0}}},
		"streamSettings": vmessStream,
	}, egressNodeConfig{
		Protocol: "vmess", Server: "127.0.0.1", Port: vmessPort, UUID: uuid,
		Network: "ws", Path: "/ws", Host: "localhost", Security: "tls", SNI: "localhost", AllowInsecure: true, PinnedCertSHA256: certPin,
	})

	realityDest := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer realityDest.Close()
	realityDestAddr := strings.TrimPrefix(realityDest.URL, "https://")
	vlessPort := freePort(t)
	releasePort(vlessPort)
	run("vless-reality", map[string]interface{}{
		"listen": "127.0.0.1", "port": vlessPort, "protocol": "vless",
		"settings": map[string]interface{}{
			"clients":    []map[string]interface{}{{"id": uuid, "flow": "xtls-rprx-vision"}},
			"decryption": "none",
		},
		"streamSettings": map[string]interface{}{
			"network": "tcp", "security": "reality",
			"realitySettings": map[string]interface{}{
				"show": false, "dest": realityDestAddr, "xver": 0,
				"serverNames": []string{"localhost"},
				"privateKey":  realityPrivate,
				"shortIds":    []string{"abcd"},
			},
		},
	}, egressNodeConfig{
		Protocol: "vless", Server: "127.0.0.1", Port: vlessPort, UUID: uuid,
		Network: "tcp", Security: "reality", SNI: "localhost",
		PublicKey: realityPublic, ShortID: "abcd", Flow: "xtls-rprx-vision", Fingerprint: "chrome",
	})

	trojanPort := freePort(t)
	releasePort(trojanPort)
	run("trojan", map[string]interface{}{
		"listen": "127.0.0.1", "port": trojanPort, "protocol": "trojan",
		"settings":       map[string]interface{}{"clients": []map[string]interface{}{{"password": "trojan-secret"}}},
		"streamSettings": tlsInbound(),
	}, egressNodeConfig{
		Protocol: "trojan", Server: "127.0.0.1", Port: trojanPort, Password: "trojan-secret",
		Network: "tcp", Security: "tls", SNI: "localhost", AllowInsecure: true, PinnedCertSHA256: certPin,
	})

	hy2Port := freePort(t)
	releasePort(hy2Port)
	hy2Stream := tlsInbound()
	hy2Stream["network"] = "hysteria"
	hy2Stream["hysteriaSettings"] = map[string]interface{}{"version": 2, "auth": "hy2-secret"}
	hy2Stream["finalmask"] = map[string]interface{}{
		"udp": []map[string]interface{}{
			{"type": "salamander", "settings": map[string]interface{}{"password": "obfs-secret"}},
		},
	}
	run("hysteria2-salamander", map[string]interface{}{
		"listen": "127.0.0.1", "port": hy2Port, "protocol": "hysteria",
		"settings":       map[string]interface{}{"version": 2, "clients": []map[string]interface{}{{"auth": "hy2-secret"}}},
		"streamSettings": hy2Stream,
	}, egressNodeConfig{
		Protocol: "hysteria2", Server: "127.0.0.1", Port: hy2Port, Password: "hy2-secret",
		SNI: "localhost", AllowInsecure: true, PinnedCertSHA256: certPin, Obfs: "salamander", ObfsPassword: "obfs-secret",
	})

}
