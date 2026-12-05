package app

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDesktopTunnelClient_ConnectAndProxyLocalPort(t *testing.T) {
	// 1. Start mock local LiveKit TCP target
	localLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen local: %v", err)
	}
	defer localLn.Close()
	localPort := localLn.Addr().(*net.TCPAddr).Port

	go func() {
		c, err := localLn.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 256)
		n, _ := c.Read(buf)
		_, _ = c.Write([]byte("LOCAL_OK:" + string(buf[:n])))
	}()

	// 2. Start mock WS ingress gateway
	gotData := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/node/tunnel" {
			http.NotFound(w, r)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Fatal("hijack unsupported")
		}
		conn, rw, err := hj.Hijack()
		if err != nil {
			t.Fatalf("hijack: %v", err)
		}
		defer conn.Close()

		key := r.Header.Get("Sec-WebSocket-Key")
		h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		accept := base64.StdEncoding.EncodeToString(h[:])
		_, _ = rw.WriteString(
			"HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + accept + "\r\n\r\n",
		)
		_ = rw.Flush()

		openMsg, _ := json.Marshal(map[string]any{
			"type":       "rtc_proxy_open",
			"streamId":   "s1",
			"targetPort": localPort,
			"initBase64": base64.StdEncoding.EncodeToString([]byte("HELLO_LK")),
		})
		// Unmasked server-to-client text frame
		frame := append([]byte{0x81, byte(len(openMsg))}, openMsg...)
		_, _ = conn.Write(frame)

		br := bufio.NewReader(conn)
		for {
			op, payload, rErr := readWSFrame(br)
			if rErr != nil {
				return
			}
			if op == 0x01 {
				var m struct {
					Type       string `json:"type"`
					DataBase64 string `json:"dataBase64"`
				}
				if json.Unmarshal(payload, &m) == nil && m.Type == "rtc_proxy_data" {
					raw, _ := base64.StdEncoding.DecodeString(m.DataBase64)
					gotData <- string(raw)
					return
				}
			}
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_ = startDesktopTunnel(ctx, srv.URL, "desk-test-1", "test-tok")

	select {
	case d := <-gotData:
		if !strings.Contains(d, fmt.Sprintf("LOCAL_OK:%s", "HELLO_LK")) {
			t.Fatalf("unexpected proxied payload: %q", d)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for tunnel rtc_proxy_data")
	}
}
