package main

// Native egress dialers: SOCKS5 and HTTP CONNECT proxies are spoken directly
// in Go. Kernel protocols (ss/vmess/vless/trojan/hysteria2) are converted
// to a local SOCKS5 inbound by the managed xray kernel (egress_xray.go) and
// then dialed the same way.

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const egressDialTimeout = 15 * time.Second

// egressNodeDialer returns a DialContext that reaches the target through
// the node. It never falls back to a direct dial.
func egressNodeDialer(db *DB, node egressNode) (func(ctx context.Context, network, address string) (net.Conn, error), error) {
	var config egressNodeConfig
	if err := json.Unmarshal([]byte(node.configJSON), &config); err != nil || config.Server == "" {
		return nil, fmt.Errorf("节点配置损坏，请删除后重新导入")
	}
	switch config.Protocol {
	case "socks5":
		proxyAddr := net.JoinHostPort(config.Server, strconv.Itoa(config.Port))
		return func(ctx context.Context, network, address string) (net.Conn, error) {
			return socks5Dial(ctx, proxyAddr, config.Username, config.Password, address)
		}, nil
	case "http", "https":
		return func(ctx context.Context, network, address string) (net.Conn, error) {
			return httpConnectDial(ctx, config, address)
		}, nil
	case "ss", "vmess", "vless", "trojan", "hysteria2":
		if config.Plugin != "" {
			return nil, fmt.Errorf("带 plugin（%s）的 ss 节点暂不支持", config.Plugin)
		}
		return func(ctx context.Context, network, address string) (net.Conn, error) {
			localAddr, err := ensureEgressKernelNode(db, node, config)
			if err != nil {
				return nil, err
			}
			return socks5Dial(ctx, localAddr, "", "", address)
		}, nil
	default:
		return nil, fmt.Errorf("不支持的节点协议 %q", config.Protocol)
	}
}

func dialTCPContext(ctx context.Context, address string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: egressDialTimeout}
	return dialer.DialContext(ctx, "tcp", address)
}

// socks5Dial opens a TCP connection to address (host:port, hostname allowed)
// through a SOCKS5 proxy, with optional username/password auth.
func socks5Dial(ctx context.Context, proxyAddr, username, password, address string) (net.Conn, error) {
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return nil, fmt.Errorf("egress dial: invalid target %q", address)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("egress dial: invalid target port")
	}
	conn, err := dialTCPContext(ctx, proxyAddr)
	if err != nil {
		return nil, fmt.Errorf("connect socks5 proxy: %w", err)
	}
	deadline := time.Now().Add(egressDialTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetDeadline(deadline)
	fail := func(err error) (net.Conn, error) {
		conn.Close()
		return nil, err
	}
	methods := []byte{0x00}
	if username != "" {
		methods = []byte{0x00, 0x02}
	}
	if _, err := conn.Write(append([]byte{0x05, byte(len(methods))}, methods...)); err != nil {
		return fail(fmt.Errorf("socks5 handshake: %w", err))
	}
	reply := make([]byte, 2)
	if _, err := readFull(conn, reply); err != nil {
		return fail(fmt.Errorf("socks5 handshake: %w", err))
	}
	if reply[0] != 0x05 {
		return fail(fmt.Errorf("socks5 handshake: unexpected version %d", reply[0]))
	}
	switch reply[1] {
	case 0x00:
	case 0x02:
		if username == "" {
			return fail(fmt.Errorf("socks5 proxy requires authentication"))
		}
		if len(username) > 255 || len(password) > 255 {
			return fail(fmt.Errorf("socks5 credentials too long"))
		}
		auth := []byte{0x01, byte(len(username))}
		auth = append(auth, username...)
		auth = append(auth, byte(len(password)))
		auth = append(auth, password...)
		if _, err := conn.Write(auth); err != nil {
			return fail(fmt.Errorf("socks5 auth: %w", err))
		}
		authReply := make([]byte, 2)
		if _, err := readFull(conn, authReply); err != nil {
			return fail(fmt.Errorf("socks5 auth: %w", err))
		}
		if authReply[1] != 0x00 {
			return fail(fmt.Errorf("socks5 authentication failed"))
		}
	default:
		return fail(fmt.Errorf("socks5 proxy refused authentication methods"))
	}
	request := []byte{0x05, 0x01, 0x00}
	if ip := net.ParseIP(host); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			request = append(request, 0x01)
			request = append(request, v4...)
		} else {
			request = append(request, 0x04)
			request = append(request, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return fail(fmt.Errorf("egress dial: target hostname too long"))
		}
		request = append(request, 0x03, byte(len(host)))
		request = append(request, host...)
	}
	request = append(request, byte(port>>8), byte(port))
	if _, err := conn.Write(request); err != nil {
		return fail(fmt.Errorf("socks5 connect: %w", err))
	}
	header := make([]byte, 4)
	if _, err := readFull(conn, header); err != nil {
		return fail(fmt.Errorf("socks5 connect: %w", err))
	}
	if header[0] != 0x05 {
		return fail(fmt.Errorf("socks5 connect: unexpected version %d", header[0]))
	}
	if header[1] != 0x00 {
		return fail(fmt.Errorf("socks5 connect refused (code %d)", header[1]))
	}
	var boundLen int
	switch header[3] {
	case 0x01:
		boundLen = 4
	case 0x03:
		length := make([]byte, 1)
		if _, err := readFull(conn, length); err != nil {
			return fail(fmt.Errorf("socks5 connect: %w", err))
		}
		boundLen = int(length[0])
	case 0x04:
		boundLen = 16
	default:
		return fail(fmt.Errorf("socks5 connect: unexpected address type %d", header[3]))
	}
	if _, err := readFull(conn, make([]byte, boundLen+2)); err != nil {
		return fail(fmt.Errorf("socks5 connect: %w", err))
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

func readFull(conn net.Conn, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := conn.Read(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// httpConnectDial opens a TCP connection through an HTTP CONNECT proxy.
// https nodes wrap the proxy connection itself in TLS first.
func httpConnectDial(ctx context.Context, config egressNodeConfig, address string) (net.Conn, error) {
	proxyAddr := net.JoinHostPort(config.Server, strconv.Itoa(config.Port))
	conn, err := dialTCPContext(ctx, proxyAddr)
	if err != nil {
		return nil, fmt.Errorf("connect http proxy: %w", err)
	}
	deadline := time.Now().Add(egressDialTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetDeadline(deadline)
	fail := func(err error) (net.Conn, error) {
		conn.Close()
		return nil, err
	}
	if config.Protocol == "https" {
		tlsConn := tls.Client(conn, &tls.Config{
			ServerName:         config.Server,
			InsecureSkipVerify: config.AllowInsecure, // #nosec G402 -- only when the node link itself requests it.
			MinVersion:         tls.VersionTLS12,
		})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return fail(fmt.Errorf("tls to https proxy: %w", err))
		}
		conn = tlsConn
	}
	var builder strings.Builder
	fmt.Fprintf(&builder, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Connection: Keep-Alive\r\n", address, address)
	if config.Username != "" {
		credentials := base64.StdEncoding.EncodeToString([]byte(config.Username + ":" + config.Password))
		fmt.Fprintf(&builder, "Proxy-Authorization: Basic %s\r\n", credentials)
	}
	builder.WriteString("\r\n")
	if _, err := conn.Write([]byte(builder.String())); err != nil {
		return fail(fmt.Errorf("http proxy connect: %w", err))
	}
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return fail(fmt.Errorf("http proxy connect: %w", err))
	}
	if resp.StatusCode != http.StatusOK {
		return fail(fmt.Errorf("http proxy connect refused: HTTP %d", resp.StatusCode))
	}
	_ = conn.SetDeadline(time.Time{})
	if reader.Buffered() > 0 {
		return &bufferedConn{Conn: conn, reader: reader}, nil
	}
	return conn, nil
}

type bufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	return c.reader.Read(p)
}
