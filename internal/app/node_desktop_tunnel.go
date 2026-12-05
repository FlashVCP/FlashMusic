package app

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"
)

type tunnelClient struct {
	endpoint string
	nodeID   string
	token    string

	mu      sync.Mutex
	conn    net.Conn
	streams map[string]net.Conn
}

func startDesktopTunnel(ctx context.Context, endpoint, nodeID, token string) *tunnelClient {
	tc := &tunnelClient{
		endpoint: strings.TrimRight(strings.TrimSpace(endpoint), "/"),
		nodeID:   strings.TrimSpace(nodeID),
		token:    strings.TrimSpace(token),
		streams:  make(map[string]net.Conn),
	}
	go tc.runLoop(ctx)
	return tc
}

func (tc *tunnelClient) runLoop(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			tc.closeAll()
			return
		}
		_ = tc.connectAndServe(ctx)
		select {
		case <-ctx.Done():
			tc.closeAll()
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func (tc *tunnelClient) closeAll() {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	if tc.conn != nil {
		_ = tc.conn.Close()
		tc.conn = nil
	}
	for id, s := range tc.streams {
		_ = s.Close()
		delete(tc.streams, id)
	}
}

func (tc *tunnelClient) connectAndServe(ctx context.Context) error {
	u, err := url.Parse(tc.endpoint)
	if err != nil {
		return err
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		if u.Scheme == "https" || u.Scheme == "wss" {
			host += ":443"
		} else {
			host += ":80"
		}
	}

	var conn net.Conn
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	if u.Scheme == "https" || u.Scheme == "wss" {
		conn, err = tls.DialWithDialer(dialer, "tcp", host, &tls.Config{MinVersion: tls.VersionTLS12})
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", host)
	}
	if err != nil {
		return err
	}

	keyBytes := make([]byte, 16)
	_, _ = rand.Read(keyBytes)
	wsKey := base64.StdEncoding.EncodeToString(keyBytes)
	reqPath := "/api/v1/node/tunnel?nodeId=" + url.QueryEscape(tc.nodeID)
	if tc.token != "" {
		reqPath += "&token=" + url.QueryEscape(tc.token)
	}

	handshake := fmt.Sprintf(
		"GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n",
		reqPath, u.Host, wsKey,
	)
	if _, err := conn.Write([]byte(handshake)); err != nil {
		_ = conn.Close()
		return err
	}

	reader := bufio.NewReader(conn)
	var statusLine string
	expectedAccept := computeWSAccept(wsKey)
	gotAccept := ""
	for i := 0; i < 64; i++ {
		line, rErr := reader.ReadString('\n')
		if rErr != nil {
			_ = conn.Close()
			return rErr
		}
		trimmed := strings.TrimSpace(line)
		if i == 0 {
			statusLine = trimmed
			continue
		}
		if trimmed == "" {
			break
		}
		if parts := strings.SplitN(trimmed, ":", 2); len(parts) == 2 && strings.EqualFold(strings.TrimSpace(parts[0]), "Sec-WebSocket-Accept") {
			gotAccept = strings.TrimSpace(parts[1])
		}
	}
	if !strings.Contains(statusLine, "101") || gotAccept != expectedAccept {
		_ = conn.Close()
		return errors.New("websocket handshake rejected")
	}

	tc.mu.Lock()
	tc.conn = conn
	tc.mu.Unlock()

	done := make(chan struct{})
	defer func() {
		close(done)
		tc.closeAll()
	}()

	go func() {
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
				_ = tc.writeTextFrame(conn, `{"type":"heartbeat"}`)
			}
		}
	}()

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		opcode, payload, fErr := readWSFrame(reader)
		if fErr != nil {
			return fErr
		}
		switch opcode {
		case 0x08:
			return io.EOF
		case 0x09:
			_ = tc.writeFrame(conn, 0x0A, payload)
		case 0x01:
			tc.handleTunnelMessage(conn, payload)
		}
	}
}

func (tc *tunnelClient) handleTunnelMessage(conn net.Conn, payload []byte) {
	var msg struct {
		Type       string `json:"type"`
		StreamID   string `json:"streamId"`
		TargetPort int    `json:"targetPort"`
		InitBase64 string `json:"initBase64"`
		DataBase64 string `json:"dataBase64"`
	}
	if json.Unmarshal(payload, &msg) != nil {
		return
	}

	switch msg.Type {
	case "rtc_proxy_open":
		if msg.StreamID == "" || msg.TargetPort <= 0 || msg.TargetPort > 65535 {
			return
		}
		localConn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", msg.TargetPort), 2*time.Second)
		if err != nil {
			closeMsg, _ := json.Marshal(map[string]string{"type": "rtc_proxy_close", "streamId": msg.StreamID})
			_ = tc.writeTextFrame(conn, string(closeMsg))
			return
		}
		tc.mu.Lock()
		tc.streams[msg.StreamID] = localConn
		tc.mu.Unlock()

		if msg.InitBase64 != "" {
			if raw, dErr := base64.StdEncoding.DecodeString(msg.InitBase64); dErr == nil && len(raw) > 0 {
				_, _ = localConn.Write(raw)
			}
		}

		go func(streamID string, s net.Conn) {
			buf := make([]byte, 16*1024)
			for {
				n, rErr := s.Read(buf)
				if n > 0 {
					out, _ := json.Marshal(map[string]string{
						"type":       "rtc_proxy_data",
						"streamId":   streamID,
						"dataBase64": base64.StdEncoding.EncodeToString(buf[:n]),
					})
					if wErr := tc.writeTextFrame(conn, string(out)); wErr != nil {
						break
					}
				}
				if rErr != nil {
					break
				}
			}
			tc.mu.Lock()
			delete(tc.streams, streamID)
			tc.mu.Unlock()
			_ = s.Close()
			closeMsg, _ := json.Marshal(map[string]string{"type": "rtc_proxy_close", "streamId": streamID})
			_ = tc.writeTextFrame(conn, string(closeMsg))
		}(msg.StreamID, localConn)

	case "rtc_proxy_data":
		if msg.StreamID == "" || msg.DataBase64 == "" {
			return
		}
		tc.mu.Lock()
		s := tc.streams[msg.StreamID]
		tc.mu.Unlock()
		if s != nil {
			if raw, err := base64.StdEncoding.DecodeString(msg.DataBase64); err == nil && len(raw) > 0 {
				_, _ = s.Write(raw)
			}
		}

	case "rtc_proxy_close":
		if msg.StreamID == "" {
			return
		}
		tc.mu.Lock()
		s := tc.streams[msg.StreamID]
		delete(tc.streams, msg.StreamID)
		tc.mu.Unlock()
		if s != nil {
			_ = s.Close()
		}
	}
}

func (tc *tunnelClient) writeTextFrame(conn net.Conn, text string) error {
	return tc.writeFrame(conn, 0x01, []byte(text))
}

func (tc *tunnelClient) writeFrame(conn net.Conn, opcode byte, payload []byte) error {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	if tc.conn != conn || conn == nil {
		return net.ErrClosed
	}
	return writeMaskedWSFrame(conn, opcode, payload)
}

func computeWSAccept(key string) string {
	h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(h[:])
}

func writeMaskedWSFrame(w io.Writer, opcode byte, payload []byte) error {
	mask := make([]byte, 4)
	_, _ = rand.Read(mask)

	var header []byte
	n := len(payload)
	if n < 126 {
		header = []byte{0x80 | opcode, 0x80 | byte(n)}
	} else if n < 65536 {
		header = make([]byte, 4)
		header[0] = 0x80 | opcode
		header[1] = 0x80 | 126
		binary.BigEndian.PutUint16(header[2:4], uint16(n))
	} else {
		header = make([]byte, 10)
		header[0] = 0x80 | opcode
		header[1] = 0x80 | 127
		binary.BigEndian.PutUint64(header[2:10], uint64(n))
	}

	masked := make([]byte, n)
	for i := 0; i < n; i++ {
		masked[i] = payload[i] ^ mask[i%4]
	}

	frame := make([]byte, 0, len(header)+4+n)
	frame = append(frame, header...)
	frame = append(frame, mask...)
	frame = append(frame, masked...)
	_, err := w.Write(frame)
	return err
}

func readWSFrame(r *bufio.Reader) (byte, []byte, error) {
	b0, err := r.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	b1, err := r.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	opcode := b0 & 0x0F
	masked := (b1 & 0x80) != 0
	length := uint64(b1 & 0x7F)
	switch length {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return 0, nil, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	if length > 4*1024*1024 {
		return 0, nil, errors.New("frame too large")
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(r, mask[:]); err != nil {
			return 0, nil, err
		}
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	return opcode, payload, nil
}
