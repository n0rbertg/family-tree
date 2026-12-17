package httpd

import (
	"context"
	"io"
	"net/http"
	"time"
)

// timeouts are the server-wide limits of a connection. They are tight on
// purpose and apply to every request unless its route says otherwise:
//
//   - readHeader bounds the request line and headers (a client that sends
//     its headers a byte at a time is cut off here);
//   - read bounds the whole request, body included, counted from its first
//     byte (a body sent a byte at a time is cut off here);
//   - write bounds the response, counted from the end of the headers;
//   - idle is how long a kept-alive connection may wait for a next request.
//
// None of them stops a handler that is at work: net/http takes the read
// deadline off once the body has been read, and the write deadline only
// fails the writes that come after it. A handler that overruns `write`
// finds that its answer can no longer be sent, and the client sees the
// connection close. Work that may take that long belongs on a route with
// Limits of its own.
type timeouts struct {
	readHeader, read, write, idle time.Duration
}

// The app only ever talks to nginx on loopback, which buffers slow clients,
// so the defaults can be tight.
var defaultTimeouts = timeouts{
	readHeader: 10 * time.Second,
	read:       30 * time.Second,
	write:      60 * time.Second,
	idle:       120 * time.Second,
}

// Limits are the time limits of one route for which the server-wide ones do
// not fit: an upload, a download that is streamed (export, photos), or work
// that takes longer than half a minute (an import). They replace the
// server's read and write timeouts for that route; the header timeout always
// applies.
//
//	Limits{Total: 5 * time.Minute}                    a long request, bounded as a whole
//	Limits{Idle: 30 * time.Second}                    a stream of any length that must keep moving
//	Limits{Idle: 30 * time.Second, Total: time.Hour}  both
type Limits struct {
	// Total bounds the whole exchange, from the moment the handler starts:
	// reading the body, the work, writing the response. When it is over,
	// reads and writes fail and the request's context is cancelled. Zero
	// means no bound (then Idle must be set).
	Total time.Duration
	// Idle, when set, bounds every single read of the request body and
	// every single write of the response instead of the exchange as a
	// whole: a transfer may take as long as it takes, but one that stalls
	// for this long is cut off. While the handler neither reads nor writes
	// (it is computing) only Total applies. The response must be written
	// in pieces (io.Copy does): one Write is one piece.
	Idle time.Duration
}

func (l Limits) isZero() bool { return l == Limits{} }

// withLimits runs next under l instead of the server-wide read and write
// timeouts. Deadlines are set on the connection through
// http.ResponseController, the way net/http means them to be changed for
// one request.
func withLimits(l Limits, next http.Handler) http.Handler {
	if l.Total <= 0 && l.Idle <= 0 {
		panic("httpd: a route's Limits need Total, Idle or both")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d := &deadlines{rc: http.NewResponseController(w), idle: l.Idle}
		if l.Total > 0 {
			d.end = time.Now().Add(l.Total)
			ctx, cancel := context.WithDeadline(r.Context(), d.end)
			defer cancel()
			r = r.WithContext(ctx)
		}
		// From here on the server's deadlines are replaced. Without Idle
		// both directions simply run until the end of Total; with Idle the
		// deadline moves with every read and write.
		_ = d.rc.SetReadDeadline(d.end)
		_ = d.rc.SetWriteDeadline(d.end)
		if l.Idle > 0 {
			if r.Body != nil && r.Body != http.NoBody {
				r.Body = &idleBody{ReadCloser: r.Body, d: d}
			}
			w = &idleWriter{ResponseWriter: w, d: d}
		}
		next.ServeHTTP(w, r)
	})
}

type deadlines struct {
	rc   *http.ResponseController
	idle time.Duration
	end  time.Time // zero: no end
}

// next is the deadline of an operation that starts now.
func (d *deadlines) next() time.Time {
	t := time.Now().Add(d.idle)
	if !d.end.IsZero() && d.end.Before(t) {
		return d.end
	}
	return t
}

// idleBody gives every read of a request body its own deadline.
type idleBody struct {
	io.ReadCloser
	d *deadlines
}

// (Once the body has been read to its end, net/http takes the read deadline
// off the connection by itself, so the deadline of the last read does not
// strike while the handler works on what it received.)
func (b *idleBody) Read(p []byte) (int, error) {
	_ = b.d.rc.SetReadDeadline(b.d.next())
	return b.ReadCloser.Read(p)
}

// idleWriter gives every write of a response its own deadline. It has no
// ReadFrom on purpose: io.Copy then writes in pieces, and each piece renews
// the deadline.
type idleWriter struct {
	http.ResponseWriter
	d *deadlines
}

func (w *idleWriter) Write(p []byte) (int, error) {
	_ = w.d.rc.SetWriteDeadline(w.d.next())
	return w.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach the connection.
func (w *idleWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
