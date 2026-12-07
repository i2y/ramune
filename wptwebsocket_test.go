package ramune_test

// A small RFC 6455 server standing in for pywebsocket in the WPT websockets
// tests. It implements the handlers their default variants use; browser-only
// handlers such as cookies are outside this shell's scope.

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	wptWSServerOnce sync.Once
	wptWSServerPort int
)

type wptWSFrame struct {
	fin     bool
	op      byte
	payload []byte
}

func wptWSAccept(key string) string {
	h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(h[:])
}

func startWPTWebSocketServer() int {
	wptWSServerOnce.Do(func() {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			panic(err)
		}
		wptWSServerPort = ln.Addr().(*net.TCPAddr).Port
		go func() {
			for {
				conn, err := ln.Accept()
				if err == nil {
					go serveWPTWebSocket(conn)
				}
			}
		}()
	})
	return wptWSServerPort
}

func serveWPTWebSocket(conn net.Conn) {
	defer conn.Close()
	br := bufio.NewReader(conn)
	bw := bufio.NewWriter(conn)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	path := req.URL.Path
	if strings.Contains(path, "handshake_sleep_2") {
		time.Sleep(2 * time.Second)
	}
	key := req.Header.Get("Sec-WebSocket-Key")
	if key == "" {
		return
	}
	if strings.Contains(path, "/invalid") {
		conn.Write([]byte("FOO BAR BAZ\r\n\r\n"))
		return
	}
	accept := wptWSAccept(key)
	if strings.Contains(path, "wrong_accept_key") {
		accept = "thisisawrongacceptkey"
	}
	fmt.Fprintf(bw, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Accept: %s\r\n", accept)
	protocol := ""
	if !strings.Contains(path, "handshake_no_protocol") {
		offered := req.Header.Get("Sec-WebSocket-Protocol")
		if offered != "" {
			parts := strings.Split(offered, ",")
			first := strings.TrimSpace(parts[0])
			if strings.Contains(path, "handshake_protocol") {
				first = "foobar"
			}
			if path == "/echo" {
				for _, p := range parts {
					if strings.TrimSpace(p) == "echo" {
						first = "echo"
						break
					}
				}
			}
			protocol = first
		}
	}
	if protocol != "" {
		fmt.Fprintf(bw, "Sec-WebSocket-Protocol: %s\r\n", protocol)
	}
	bw.WriteString("\r\n")
	if bw.Flush() != nil {
		return
	}

	writeClose := func(code int, reason string) {
		var payload []byte
		if code >= 0 {
			payload = make([]byte, 2+len(reason))
			binary.BigEndian.PutUint16(payload, uint16(code))
			copy(payload[2:], reason)
		}
		writeWPTWSFrame(bw, 8, payload, true)
	}

	if strings.Contains(path, "simple_handshake") {
		writeClose(1001, "PASS")
		br.Peek(1)
		return
	}
	if strings.Contains(path, "remote-close") {
		q, _ := url.ParseQuery(req.URL.RawQuery)
		if q.Has("abrupt") {
			writeWPTWSFrame(bw, 9, []byte("ping"), true)
			time.Sleep(20 * time.Millisecond)
			return
		}
		code := -1
		reason := ""
		if q.Has("code") {
			code, _ = strconv.Atoi(q.Get("code"))
			reason = q.Get("reason")
		}
		writeClose(code, reason)
		return
	}
	if strings.Contains(path, "protocol_array") && protocol != "" {
		writeWPTWSFrame(bw, 1, []byte(protocol), true)
	}
	if strings.Contains(path, "/referrer") {
		referrer := req.Header.Get("Referer")
		if referrer == "" {
			referrer = "MISSING AS PER FETCH"
		}
		writeWPTWSFrame(bw, 1, []byte(referrer), true)
	}
	if strings.Contains(path, "/origin") {
		writeWPTWSFrame(bw, 1, []byte(req.Header.Get("Origin")), true)
	}

	var messageOp byte
	var fragmented bool
	var message []byte
	for {
		if strings.Contains(path, "receive-many-with-backpressure") {
			// pywebsocket sleeps before each read so that TCP backpressure
			// builds while the client is sending its large messages.
			time.Sleep(100 * time.Millisecond)
		}
		f, err := readWPTWSFrame(br)
		if err != nil {
			return
		}
		switch f.op {
		case 9:
			writeWPTWSFrame(bw, 10, f.payload, true)
		case 10:
		case 8:
			if strings.Contains(path, "passive-close-abort") {
				return
			}
			if strings.Contains(path, "delayed-passive-close") {
				time.Sleep(time.Second)
			}
			writeWPTWSFrame(bw, 8, f.payload, true)
			return
		case 1, 2:
			if f.fin {
				handleWPTWSMessage(conn, br, bw, path, f.op, f.payload)
			} else {
				fragmented = true
				messageOp = f.op
				message = append([]byte(nil), f.payload...)
			}
		case 0:
			if !fragmented {
				return
			}
			message = append(message, f.payload...)
			if f.fin {
				handleWPTWSMessage(conn, br, bw, path, messageOp, message)
				fragmented = false
				message = nil
			}
		}
	}
}

func handleWPTWSMessage(conn net.Conn, br *bufio.Reader, bw *bufio.Writer, path string, op byte, payload []byte) {
	if strings.Contains(path, "receive-many-with-backpressure") {
		writeWPTWSFrame(bw, 1, []byte(strconv.Itoa(len(payload))), true)
		return
	}
	if strings.Contains(path, "empty-message") {
		if op == 1 && len(payload) == 0 {
			writeWPTWSFrame(bw, 1, []byte("pass"), true)
		} else {
			writeWPTWSFrame(bw, 1, []byte("fail"), true)
		}
		return
	}
	if strings.Contains(path, "echo-query") {
		writeWPTWSFrame(bw, op, payload, true)
		return
	}
	writeWPTWSFrame(bw, op, payload, true)
	// echo_wsh.py returns after the Goodbye message, which makes pywebsocket
	// start its closing handshake.
	if strings.Contains(path, "/echo") && op == 1 && string(payload) == "Goodbye" {
		writeWPTWSFrame(bw, 8, nil, true)
	}
}

func readWPTWSFrame(r *bufio.Reader) (wptWSFrame, error) {
	var f wptWSFrame
	h := make([]byte, 2)
	if _, err := io.ReadFull(r, h); err != nil {
		return f, err
	}
	f.fin = h[0]&128 != 0
	f.op = h[0] & 15
	masked := h[1]&128 != 0
	n := uint64(h[1] & 127)
	if n == 126 {
		var x [2]byte
		if _, err := io.ReadFull(r, x[:]); err != nil {
			return f, err
		}
		n = uint64(binary.BigEndian.Uint16(x[:]))
	} else if n == 127 {
		var x [8]byte
		if _, err := io.ReadFull(r, x[:]); err != nil {
			return f, err
		}
		n = binary.BigEndian.Uint64(x[:])
	}
	if n > 64<<20 {
		return f, fmt.Errorf("oversize")
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(r, mask[:]); err != nil {
			return f, err
		}
	}
	f.payload = make([]byte, int(n))
	if _, err := io.ReadFull(r, f.payload); err != nil {
		return f, err
	}
	if masked {
		for i := range f.payload {
			f.payload[i] ^= mask[i&3]
		}
	}
	return f, nil
}

func writeWPTWSFrame(w *bufio.Writer, op byte, payload []byte, fin bool) error {
	first := op
	if fin {
		first |= 128
	}
	if err := w.WriteByte(first); err != nil {
		return err
	}
	n := len(payload)
	if n <= 125 {
		w.WriteByte(byte(n))
	} else if n <= 65535 {
		w.WriteByte(126)
		var x [2]byte
		binary.BigEndian.PutUint16(x[:], uint16(n))
		w.Write(x[:])
	} else {
		w.WriteByte(127)
		var x [8]byte
		binary.BigEndian.PutUint64(x[:], uint64(n))
		w.Write(x[:])
	}
	w.Write(payload)
	return w.Flush()
}

func substituteWPTWebSocketTemplates(src string, port int) string {
	p := strconv.Itoa(port)
	repl := map[string]string{
		"{{host}}":            "127.0.0.1",
		"{{hosts[alt][]}}":    "127.0.0.1",
		"{{hosts[alt][www]}}": "127.0.0.1",
		"{{ports[ws][0]}}":    p,
	}
	for k, v := range repl {
		src = strings.ReplaceAll(src, k, v)
	}
	return src
}
