package httpd

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The tests below run against a real listener with server-wide timeouts of
// a few hundred milliseconds in place of the real ones, and check what
// happens to clients that are slower than that, with and without limits of
// the route's own. Upper bounds are generous (the test machine may be
// busy); what matters is that every case ends, and on which side of the
// timeout.

const generous = 8 * time.Second

func dial(t *testing.T, addr string) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(generous))
	return conn
}

// head is the request line and headers of an API request as nginx forwards
// it from the application's own page, without the final empty line.
func head(method, target string, extra ...string) string {
	h := method + " " + target + " HTTP/1.1\r\n" +
		"Host: " + testHost + "\r\n" +
		ProxySecretHeader + ": " + testSecret + "\r\n" +
		RequestHeader + ": 1\r\n" +
		"Connection: close\r\n"
	for i := 0; i < len(extra); i += 2 {
		h += extra[i] + ": " + extra[i+1] + "\r\n"
	}
	return h
}

func send(t *testing.T, conn net.Conn, s string) {
	t.Helper()
	if _, err := io.WriteString(conn, s); err != nil {
		t.Fatalf("send: %v", err)
	}
}

// answer reads one response from the connection.
func answer(conn net.Conn) (status int, text string, err error) {
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), err
}

// closedWithoutAnswer waits until the server closes the connection and
// reports how long that took. Anything the server sent first fails the test.
func closedWithoutAnswer(t *testing.T, conn net.Conn, what string) time.Duration {
	t.Helper()
	start := time.Now()
	got, err := io.ReadAll(conn)
	if err != nil {
		t.Errorf("%s: the server did not close the connection: %v", what, err)
	}
	if len(got) != 0 {
		t.Errorf("%s: the server answered %.80q", what, got)
	}
	return time.Since(start)
}

func TestSlowHeadersAreCutOff(t *testing.T) {
	srv, _ := newTestServer(t)
	srv.tm = timeouts{readHeader: 300 * time.Millisecond, read: 5 * time.Second, write: 5 * time.Second, idle: 5 * time.Second}
	addr, _, _ := startServer(t, srv, time.Second)

	// Headers that never end.
	conn := dial(t, addr)
	send(t, conn, head("GET", "/healthz"))
	if d := closedWithoutAnswer(t, conn, "unfinished headers"); d < 150*time.Millisecond || d > generous/2 {
		t.Errorf("unfinished headers: connection closed after %v, want about 300ms", d)
	}

	// Headers that arrive a byte at a time: every byte is in time, the
	// whole is not.
	conn = dial(t, addr)
	start := time.Now()
	go func(conn net.Conn) {
		for _, b := range []byte(head("GET", "/healthz") + strings.Repeat("X-Padding: aaaaaaaaaaaaaaaa\r\n", 40)) {
			if _, err := conn.Write([]byte{b}); err != nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}(conn)
	closedWithoutAnswer(t, conn, "trickled headers")
	if d := time.Since(start); d < 150*time.Millisecond || d > generous/2 {
		t.Errorf("trickled headers: connection closed after %v, want about 300ms", d)
	}

	// A client that connects and says nothing.
	conn = dial(t, addr)
	if d := closedWithoutAnswer(t, conn, "silent connection"); d > generous/2 {
		t.Errorf("silent connection: closed after %v", d)
	}

	// The server still answers.
	conn = dial(t, addr)
	send(t, conn, head("GET", "/healthz")+"\r\n")
	if status, text, err := answer(conn); err != nil || status != 200 || text != "ok" {
		t.Errorf("after the slow clients: %d %q %v", status, text, err)
	}
}

func TestSlowBodyIsCutOffOnAnOrdinaryRoute(t *testing.T) {
	type outcome struct {
		err     error
		elapsed time.Duration
	}
	read := make(chan outcome, 4)
	srv, _ := newAPIServer(t, func(s *Server, mux *http.ServeMux) {
		s.handle(mux, "POST /api/people", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			var in personInput
			err := ReadJSON(w, r, &in)
			read <- outcome{err, time.Since(start)}
			if err != nil {
				WriteError(w, err)
				return
			}
			WriteJSON(w, http.StatusOK, in)
		}))
	})
	srv.tm = timeouts{readHeader: 300 * time.Millisecond, read: 500 * time.Millisecond, write: 5 * time.Second, idle: 5 * time.Second}
	addr, _, _ := startServer(t, srv, time.Second)
	const full = `{"given":"Ilona","surname":"Szűcs","year":1946}`
	post := head("POST", "/api/people", "Content-Type", "application/json", "Content-Length", strconv.Itoa(len(full))) + "\r\n"

	// The whole body at once: fine.
	conn := dial(t, addr)
	send(t, conn, post+full)
	if status, text, err := answer(conn); err != nil || status != 200 || !strings.Contains(text, `"surname":"Szűcs"`) {
		t.Errorf("a prompt request: %d %q %v", status, text, err)
	}
	<-read

	for name, trickle := range map[string]bool{"a body that stops half way": false, "a body sent a byte at a time": true} {
		conn = dial(t, addr)
		send(t, conn, post+full[:10])
		if trickle {
			go func(conn net.Conn) {
				for _, b := range []byte(full[10:]) {
					time.Sleep(60 * time.Millisecond)
					if _, err := conn.Write([]byte{b}); err != nil {
						return
					}
				}
			}(conn)
		}
		var got outcome
		select {
		case got = <-read:
		case <-time.After(generous):
			t.Fatalf("%s: the handler is still waiting for the body", name)
		}
		var e *Error
		if !errors.As(got.err, &e) || e.Code != CodeBodyIncomplete || e.Status != http.StatusBadRequest {
			t.Errorf("%s: ReadJSON returned %v, want body-incomplete", name, got.err)
		}
		if got.elapsed < 200*time.Millisecond || got.elapsed > generous/2 {
			t.Errorf("%s: cut off after %v, want about 500ms", name, got.elapsed)
		}
		// The client is told, in the API's own words.
		if status, text, err := answer(conn); err != nil || status != 400 || !strings.Contains(text, CodeBodyIncomplete) {
			t.Errorf("%s: answer %d %q %v", name, status, text, err)
		}
	}
}

// A handler on an ordinary route that overruns the server's timeouts is cut
// off; the same handler on a route with limits of its own is not.
func TestRouteLimitsReplaceTheServerTimeouts(t *testing.T) {
	const pieces, pause = 8, 150 * time.Millisecond // 1.2 s of streaming
	piece := bytes.Repeat([]byte("x"), 1024)
	ctxErr := make(chan error, 8)
	stream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		rc := http.NewResponseController(w)
		for range pieces {
			if _, err := w.Write(piece); err != nil {
				break
			}
			_ = rc.Flush()
			time.Sleep(pause)
		}
		time.Sleep(50 * time.Millisecond)
		ctxErr <- r.Context().Err()
	})
	work := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		time.Sleep(1200 * time.Millisecond) // an import that takes its time
		ctxErr <- r.Context().Err()
		WriteJSON(w, http.StatusOK, map[string]any{"imported": true})
	})
	srv, _ := newAPIServer(t, func(s *Server, mux *http.ServeMux) {
		s.handle(mux, "GET /api/plain/export", stream)
		s.handle(mux, "GET /api/export", stream, within(Limits{Idle: 2 * time.Second}))
		s.handle(mux, "GET /api/capped/export", stream, within(Limits{Idle: 2 * time.Second, Total: 500 * time.Millisecond}))
		s.handle(mux, "POST /api/plain/import", work)
		s.handle(mux, "POST /api/import", work, within(Limits{Total: 6 * time.Second}))
	})
	srv.tm = timeouts{readHeader: 300 * time.Millisecond, read: 400 * time.Millisecond, write: 500 * time.Millisecond, idle: 5 * time.Second}
	addr, _, _ := startServer(t, srv, time.Second)
	get := func(target string) (int, string, error) {
		conn := dial(t, addr)
		send(t, conn, head("GET", target)+"\r\n")
		return answer(conn)
	}
	post := func(target string) (int, string, error) {
		conn := dial(t, addr)
		send(t, conn, head("POST", target, "Content-Type", "application/json", "Content-Length", "2")+"\r\n{}")
		return answer(conn)
	}

	// With limits of its own: the whole stream arrives, and the request's
	// context is alive to the end.
	status, text, err := get("/api/export")
	if err != nil || status != 200 || len(text) != pieces*len(piece) {
		t.Errorf("stream on a route with an idle limit: status %d, %d bytes of %d, %v", status, len(text), pieces*len(piece), err)
	}
	if err := <-ctxErr; err != nil {
		t.Errorf("stream on a route with an idle limit: the request's context ended early: %v", err)
	}
	status, text, err = post("/api/import")
	if err != nil || status != 200 || !strings.Contains(text, "imported") {
		t.Errorf("long work on a route with a total limit: %d %q %v", status, text, err)
	}
	if err := <-ctxErr; err != nil {
		t.Errorf("long work on a route with a total limit: the request's context ended early: %v", err)
	}

	// Without: the server's write timeout ends the stream, and the answer
	// of the slow handler can no longer be written.
	status, text, err = get("/api/plain/export")
	if err == nil && len(text) == pieces*len(piece) {
		t.Errorf("stream on an ordinary route: all %d bytes arrived (status %d); the server's write timeout did not apply", len(text), status)
	}
	<-ctxErr
	if status, text, err = post("/api/plain/import"); err == nil && status == 200 {
		t.Errorf("long work on an ordinary route: answered %d %q; the server's timeouts did not apply", status, text)
	}
	<-ctxErr

	// A total limit ends a stream that keeps moving but takes too long,
	// and tells the handler through the request's context.
	status, text, err = get("/api/capped/export")
	if err == nil && len(text) == pieces*len(piece) {
		t.Errorf("stream past the route's total limit: all %d bytes arrived (status %d)", len(text), status)
	}
	// (Deadline exceeded, or cancelled by net/http, whose own watch on
	// the connection runs into the same deadline.)
	if err := <-ctxErr; !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		t.Errorf("stream past the route's total limit: the request's context says %v, want it ended", err)
	}
}

// A download whose reader stalls is cut off by the route's idle limit, so a
// client cannot hold a streaming handler for ever by not reading.
func TestStalledDownloadIsCutOff(t *testing.T) {
	type outcome struct {
		written int
		elapsed time.Duration
	}
	done := make(chan outcome, 1)
	srv, _ := newAPIServer(t, func(s *Server, mux *http.ServeMux) {
		s.handle(mux, "GET /api/export", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			chunk := make([]byte, 64<<10)
			written := 0
			for written < 512<<20 {
				n, err := w.Write(chunk)
				written += n
				if err != nil {
					break
				}
			}
			done <- outcome{written, time.Since(start)}
		}), within(Limits{Idle: 400 * time.Millisecond}))
	})
	addr, _, _ := startServer(t, srv, time.Second)
	conn := dial(t, addr)
	send(t, conn, head("GET", "/api/export")+"\r\n")
	// ... and never read.
	select {
	case got := <-done:
		if got.written >= 512<<20 {
			t.Errorf("the handler wrote all %d bytes to a client that does not read", got.written)
		}
		if got.elapsed < 300*time.Millisecond {
			t.Errorf("cut off after %v, before the idle limit", got.elapsed)
		}
	case <-time.After(generous):
		t.Fatal("the handler is still writing to a client that does not read")
	}
}

func TestUploadKeepsMovingOrIsCutOff(t *testing.T) {
	type outcome struct {
		n       int
		err     error
		elapsed time.Duration
		ctx     error
	}
	got := make(chan outcome, 4)
	upload := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		data, err := io.ReadAll(r.Body)
		// The work on what arrived (decoding a photo) may take longer than
		// one read may.
		if err == nil {
			time.Sleep(700 * time.Millisecond)
		}
		got <- outcome{len(data), err, time.Since(start), r.Context().Err()}
		if err != nil {
			WriteError(w, NewError(http.StatusBadRequest, CodeBodyIncomplete))
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"bytes": len(data)})
	})
	srv, _ := newAPIServer(t, func(s *Server, mux *http.ServeMux) {
		s.handle(mux, "PUT /api/photo", upload, accepts("image/jpeg"), within(Limits{Idle: 500 * time.Millisecond}))
		s.handle(mux, "PUT /api/capped/photo", upload, accepts("image/jpeg"), within(Limits{Idle: 500 * time.Millisecond, Total: 900 * time.Millisecond}))
	})
	srv.tm = timeouts{readHeader: 300 * time.Millisecond, read: 400 * time.Millisecond, write: 500 * time.Millisecond, idle: 5 * time.Second}
	addr, _, _ := startServer(t, srv, time.Second)
	const size = 6000
	put := func(target string) net.Conn {
		conn := dial(t, addr)
		send(t, conn, head("PUT", target, "Content-Type", "image/jpeg", "Content-Length", strconv.Itoa(size))+"\r\n")
		return conn
	}
	wait := func(what string) outcome {
		t.Helper()
		select {
		case o := <-got:
			return o
		case <-time.After(generous):
			t.Fatalf("%s: the handler is still reading", what)
			return outcome{}
		}
	}

	// Slower than the server's read timeout as a whole, but always moving:
	// 12 pieces, 100 ms apart.
	conn := put("/api/photo")
	for range 12 {
		send(t, conn, strings.Repeat("j", size/12))
		time.Sleep(100 * time.Millisecond)
	}
	if o := wait("a slow, steady upload"); o.err != nil || o.n != size || o.ctx != nil {
		t.Errorf("a slow, steady upload: %d bytes, %v, context %v", o.n, o.err, o.ctx)
	}
	if status, text, err := answer(conn); err != nil || status != 200 || !strings.Contains(text, strconv.Itoa(size)) {
		t.Errorf("a slow, steady upload: answer %d %q %v", status, text, err)
	}

	// One that stops: cut off after the idle limit, and told so.
	conn = put("/api/photo")
	send(t, conn, strings.Repeat("j", 100))
	o := wait("a stalled upload")
	if o.err == nil || o.elapsed < 300*time.Millisecond || o.elapsed > generous/2 {
		t.Errorf("a stalled upload: %d bytes, %v after %v, want an error after about 500ms", o.n, o.err, o.elapsed)
	}
	if status, _, err := answer(conn); err != nil || status != 400 {
		t.Errorf("a stalled upload: answer %d %v", status, err)
	}

	// One that keeps sending a byte now and then: the idle limit never
	// strikes, the total does.
	conn = put("/api/capped/photo")
	go func(conn net.Conn) {
		for range size {
			if _, err := conn.Write([]byte("j")); err != nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}(conn)
	o = wait("a trickled upload")
	if o.err == nil || o.elapsed < 600*time.Millisecond || o.elapsed > generous/2 {
		t.Errorf("a trickled upload: %d bytes, %v after %v, want an error after about 900ms", o.n, o.err, o.elapsed)
	}
}
