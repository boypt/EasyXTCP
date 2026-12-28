package frpc

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// The frpc webServer is only ever contacted over plain HTTP on loopback
// (GET /api/reload, /api/status, /api/visitor/{name}/config), so instead of
// net/http — whose mere import links the whole crypto/tls + crypto/x509 +
// http2 stack into the binary — Manager talks to it with this minimal
// hand-written HTTP/1.1 client: one GET, optional BasicAuth, status line +
// headers parsed, body framed by Content-Length, chunked, or connection
// close. No redirects, no gzip, no keep-alive (Connection: close).
const (
	maxHeaderBytes = 1 << 20
	maxBodyBytes   = 16 << 20
)

// doGet issues a single GET to the webServer and returns the status code and
// body. Any status code is returned without error (callers judge >= 400);
// err covers dial/write/read failures, including the overall timeout.
func (m *Manager) doGet(path string, timeout time.Duration) (int, []byte, error) {
	if strings.ContainsAny(path, " \r\n") {
		return 0, nil, fmt.Errorf("bad path %q", path)
	}
	conn, err := net.DialTimeout("tcp", m.WebAddr, timeout)
	if err != nil {
		return 0, nil, err
	}
	defer conn.Close()
	// One deadline for the whole exchange (dial already bounded above),
	// matching the old http.Client{Timeout} semantics.
	_ = conn.SetDeadline(time.Now().Add(timeout))

	var req strings.Builder
	fmt.Fprintf(&req, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n", path, m.WebAddr)
	if m.WebUser != "" {
		cred := base64.StdEncoding.EncodeToString([]byte(m.WebUser + ":" + m.WebPass))
		fmt.Fprintf(&req, "Authorization: Basic %s\r\n", cred)
	}
	req.WriteString("\r\n")
	if _, err := io.WriteString(conn, req.String()); err != nil {
		return 0, nil, err
	}

	r := bufio.NewReader(conn)
	for {
		code, headers, err := readResponseHead(r)
		if err != nil {
			return 0, nil, err
		}
		if code >= 100 && code < 200 {
			continue // informational response; the final one follows
		}
		body, err := readResponseBody(r, code, headers)
		return code, body, err
	}
}

func readLine(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	return strings.TrimRight(line, "\r\n"), err
}

// readResponseHead reads the status line and headers into a lowercase-key map
// (first value wins).
func readResponseHead(r *bufio.Reader) (int, map[string]string, error) {
	statusLine, err := readLine(r)
	if err != nil {
		return 0, nil, err
	}
	fields := strings.Fields(statusLine)
	if len(fields) < 2 || !strings.HasPrefix(fields[0], "HTTP/") {
		return 0, nil, fmt.Errorf("bad HTTP status line: %q", statusLine)
	}
	code, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, nil, fmt.Errorf("bad HTTP status code: %q", fields[1])
	}
	headers := make(map[string]string)
	total := len(statusLine)
	for {
		line, err := readLine(r)
		if err != nil {
			return 0, nil, err
		}
		if line == "" {
			return code, headers, nil
		}
		total += len(line)
		if total > maxHeaderBytes {
			return 0, nil, fmt.Errorf("HTTP headers too large")
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			return 0, nil, fmt.Errorf("bad HTTP header line: %q", line)
		}
		key = strings.ToLower(strings.TrimSpace(key))
		if _, seen := headers[key]; !seen {
			headers[key] = strings.TrimSpace(value)
		}
	}
}

func readResponseBody(r *bufio.Reader, code int, headers map[string]string) ([]byte, error) {
	if code == 204 || code == 304 {
		return nil, nil
	}
	if strings.Contains(strings.ToLower(headers["transfer-encoding"]), "chunked") {
		return readChunkedBody(r)
	}
	if cl := headers["content-length"]; cl != "" {
		n, err := strconv.ParseInt(cl, 10, 64)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("bad Content-Length: %q", cl)
		}
		if n > maxBodyBytes {
			return nil, fmt.Errorf("HTTP body too large")
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		return buf, nil
	}
	// No framing headers: the body runs to connection close (we asked for
	// Connection: close, and HTTP/1.0 peers close by default).
	body, err := io.ReadAll(io.LimitReader(r, maxBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxBodyBytes {
		return nil, fmt.Errorf("HTTP body too large")
	}
	return body, nil
}

func readChunkedBody(r *bufio.Reader) ([]byte, error) {
	var buf bytes.Buffer
	for {
		line, err := readLine(r)
		if err != nil {
			return nil, err
		}
		sizeStr, _, _ := strings.Cut(line, ";") // drop chunk extensions
		n, err := strconv.ParseInt(strings.TrimSpace(sizeStr), 16, 64)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("bad chunk size: %q", line)
		}
		if n == 0 {
			// Trailer section ends with an empty line.
			for {
				trailer, err := readLine(r)
				if err != nil {
					return nil, err
				}
				if trailer == "" {
					return buf.Bytes(), nil
				}
			}
		}
		if buf.Len()+int(n) > maxBodyBytes {
			return nil, fmt.Errorf("HTTP body too large")
		}
		if _, err := io.CopyN(&buf, r, n); err != nil {
			return nil, err
		}
		// Consume the CRLF terminating the chunk data.
		if _, err := readLine(r); err != nil {
			return nil, err
		}
	}
}
