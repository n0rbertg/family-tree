package httpd

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"familytree/internal/media"
	"familytree/internal/store"
	"familytree/internal/tree"
)

// Photos (the contract is docs/API.md "Photos").
//
// An upload is one request: the picture as the raw body, of one of
// photoTypes, past the same cross-origin and header checks as every change
// (guardAPI). The body goes straight into the pipeline (media.Library.Upload
// reads it once, at most media.MaxUpload bytes); nothing here copies it. With
// "person" the stored photo is attached to that person in the same request,
// as one journalled change of the tree that the uploader can undo. When the
// photo is stored but cannot be attached (the person was deleted meanwhile,
// the tree is read-only, the disk is full), the error names the photo, and
// the page attaches it with POST /api/people/{id}/photos without sending it
// again; a photo that is never attached is moved to the trash by the tree's
// housekeeping after its grace period (tree.ServiceOptions.OrphanGrace).
//
// Photos are served by id only, to signed-in members, as the stored JPEG or
// one of its small versions: a fixed Content-Type, nosniff (on every
// response), private immutable caching, ranges and conditional requests.
// The id names the content (its SHA-256), so an answer never goes stale.

// photoTypes are the Content-Type values an upload may have. They are a
// label for the cross-origin layer: what the file is, the pipeline decides
// from its bytes.
var photoTypes = []string{"image/jpeg", "image/png", "image/webp"}

// Time limits of the photo routes in place of the server's (see Limits).
// An upload may wait for the decoder behind two others (media.DefaultQueue,
// media.DefaultTimeout each); a photo is sent in pieces that must keep
// moving (nginx passes /api/media/ through unbuffered).
var (
	uploadTime = Limits{Idle: 30 * time.Second, Total: 5 * time.Minute}
	photoTime  = Limits{Idle: 30 * time.Second, Total: 10 * time.Minute}
)

const (
	// photoCacheControl: a photo's id is the hash of its content, so a
	// browser may keep it for ever; "private" keeps it out of shared
	// caches (photos are for signed-in members only).
	photoCacheControl = "private, max-age=31536000, immutable"
	// photoDisposition names no person and no uploaded file.
	photoDisposition = `inline; filename="photo.jpg"`

	// busyRetry is the Retry-After of photo-busy.
	busyRetry = 5 * time.Second
	// maxPersonParam bounds the "person" query parameter (an id like
	// "I12"); anything longer is not one.
	maxPersonParam = 32
)

// Error codes of the photo routes besides the media pipeline's own
// (media.Code: photo-format, photo-too-large, ...).
const (
	// 412, 416: a conditional or range request the photo cannot answer.
	CodePreconditionFailed  = "precondition-failed"
	CodeRangeNotSatisfiable = "range-not-satisfiable"
)

// photoJSON is a stored photo, in the answer to an upload.
type photoJSON struct {
	ID     string `json:"id"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	// Existed: the same photo was stored already (the same picture came
	// out of the pipeline); nothing new was stored.
	Existed bool `json:"existed"`
}

type uploadJSON struct {
	Photo photoJSON `json:"photo"`
	// Change is the attachment to the person of the request, absent
	// without one. Its seq is 0 when the person had the photo already.
	Change *changeJSON `json:"change,omitempty"`
}

// --- POST /api/media/upload ------------------------------------------------------

func (s *Server) apiUpload(c *call) (any, error) {
	if s.media == nil {
		return nil, NewError(http.StatusServiceUnavailable, CodeUnavailable)
	}
	rotate, person, err := uploadParams(c.r.URL.RawQuery)
	if err != nil {
		return nil, err
	}
	if person != "" {
		// Before the work: a photo for nobody would only wait for the sweep.
		if _, ok := s.tree.Person(person); !ok {
			return nil, NewError(http.StatusNotFound, CodeNotFound)
		}
	}
	if c.r.ContentLength > media.MaxUpload {
		return nil, photoError(&media.Error{Code: media.CodeTooLarge})
	}
	// One upload at a time per account: the page sends one after the
	// other, and a script that does not gets the busy answer.
	account := c.id.Account.ID
	if _, busy := s.uploading.LoadOrStore(account, true); busy {
		return nil, &Error{Status: http.StatusTooManyRequests, Code: string(media.CodeBusy), RetryAfter: busyRetry}
	}
	defer s.uploading.Delete(account)
	// Not more photos that nobody was given than the account's share
	// (unattached.go): they would fill the photo storage for everybody.
	if n, size := s.unattachedOf(account); n >= maxUnattachedPhotos || size >= maxUnattachedBytes {
		return nil, NewError(http.StatusConflict, CodePhotoUnattached, "max", maxUnattachedPhotos)
	}

	body := &bodyReader{r: c.r.Body}
	stored, err := s.media.Upload(c.r.Context(), body, rotate)
	if err != nil {
		return nil, s.uploadError(c, body, err)
	}
	out := uploadJSON{Photo: photoJSON{ID: stored.ID, Width: stored.Width, Height: stored.Height, Existed: stored.Existed}}
	if person == "" {
		s.noteUnattached(account, stored.ID, stored.Size)
		return out, nil
	}
	// No base revision: adding a photo reads and overwrites nothing the
	// user was looking at, and an upload takes long enough for somebody
	// else's edit to come in between. What can stand in the way (the
	// person is gone, the tree is read-only) is checked inside the change.
	// Who is uploading is asked again first: the body and the decoder can
	// take minutes, in which the device may have been signed out, the
	// account disabled or made a viewer.
	err = s.recheck(c)
	var res tree.Result
	if err == nil {
		res, err = s.tree.Apply(account, tree.AnyRev, func(t *tree.Tree) (tree.ChangeSet, error) {
			return t.AddPhoto(person, stored.ID)
		})
	}
	switch {
	case errors.Is(err, tree.ErrAlreadyLinked):
		// The same photo again (a retry whose first answer was lost):
		// nothing to change.
		ch := s.change(tree.Result{Rev: s.tree.Rev()})
		out.Change = &ch
	case err != nil:
		// Stored but not attached: the answer names the photo, so that it
		// is attached later without being sent again.
		s.noteUnattached(account, stored.ID, stored.Size)
		e := *apiError(err)
		fields := map[string]any{"photo": stored.ID}
		for k, v := range e.Fields {
			fields[k] = v
		}
		e.Fields = fields
		if e.Code == CodeInternal {
			s.log.Error("api: an uploaded photo could not be attached", "photo", stored.ID, "err", err.Error())
		}
		return nil, &e
	default:
		ch := s.change(res)
		out.Change = &ch
	}
	return out, nil
}

// uploadParams reads the query of an upload: "rotate" (0, 90, 180 or 270,
// clockwise; default 0) and "person" (optional), each at most once, and
// nothing else. A file name never travels here: the body is the picture
// and nothing else.
func uploadParams(raw string) (rotate int, person string, err error) {
	q, perr := url.ParseQuery(raw)
	if perr != nil {
		return 0, "", NewError(http.StatusBadRequest, CodeInvalidInput)
	}
	for key, vals := range q {
		if len(vals) != 1 && (key == "rotate" || key == "person") {
			return 0, "", invalidField(key)
		}
		switch key {
		case "rotate":
			n, cerr := strconv.Atoi(vals[0])
			if cerr != nil || !media.ValidRotation(n) {
				return 0, "", invalidField("rotate")
			}
			rotate = n
		case "person":
			if vals[0] == "" || len(vals[0]) > maxPersonParam {
				return 0, "", invalidField("person")
			}
			person = vals[0]
		default:
			// Not echoed back: the name is the client's text.
			return 0, "", NewError(http.StatusBadRequest, CodeInvalidInput)
		}
	}
	return rotate, person, nil
}

// bodyReader notes whether reading the body failed (the connection broke,
// the client stalled past the idle limit), as opposed to the pipeline
// refusing what was read.
type bodyReader struct {
	r   io.Reader
	err error
}

func (b *bodyReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err != nil && err != io.EOF {
		b.err = err
	}
	return n, err
}

// uploadError is the answer to an upload the pipeline did not store.
func (s *Server) uploadError(c *call, body *bodyReader, err error) error {
	var pe *media.Error
	switch {
	case errors.As(err, &pe):
		if pe.Code == media.CodeFailed {
			// A bug, or the decoder crashed: the details (never a name,
			// never content) go to the log, the page says "try again".
			s.log.Error("api: photo upload failed", "err", err.Error())
		}
		return photoError(pe)
	case store.IsFull(err):
		return NewError(http.StatusInsufficientStorage, CodeStorageFull)
	case body.err != nil:
		return NewError(http.StatusBadRequest, CodeBodyIncomplete)
	case errors.Is(err, context.DeadlineExceeded):
		// The route's time ran out while the upload waited or was decoded.
		return photoError(&media.Error{Code: media.CodeTimeout})
	case errors.Is(err, context.Canceled):
		// The browser went away; nobody reads this.
		return NewError(http.StatusBadRequest, CodeBodyIncomplete)
	}
	return err
}

// photoError is the API's answer to a photo the pipeline refused (docs/API.md
// lists them with what the page tells the user).
func photoError(e *media.Error) *Error {
	code := string(e.Code)
	switch e.Code {
	case media.CodeEmpty:
		return NewError(http.StatusBadRequest, code)
	case media.CodeTooLarge:
		return NewError(http.StatusRequestEntityTooLarge, code, "max", media.MaxUpload)
	case media.CodeFormat, media.CodeUnsupported, media.CodeDamaged:
		status := http.StatusUnsupportedMediaType
		if e.Code == media.CodeDamaged {
			status = http.StatusUnprocessableEntity
		}
		if e.Kind == "" {
			return NewError(status, code)
		}
		return NewError(status, code, "kind", string(e.Kind))
	case media.CodeTooManyPixels:
		if e.Width > 0 && e.Height > 0 {
			return NewError(http.StatusUnprocessableEntity, code, "width", e.Width, "height", e.Height)
		}
		return NewError(http.StatusUnprocessableEntity, code)
	case media.CodeTimeout, media.CodeMemory:
		return NewError(http.StatusUnprocessableEntity, code)
	case media.CodeBusy:
		return &Error{Status: http.StatusServiceUnavailable, Code: code, RetryAfter: busyRetry}
	case media.CodeRotation:
		return invalidField("rotate")
	}
	return NewError(http.StatusInternalServerError, string(media.CodeFailed))
}

// --- GET /api/media/{id}[/thumb|/avatar] ------------------------------------------

// photoETag is the ETag of a photo or of one of its small versions: the
// id names the content.
func photoETag(id string, v media.Variant) string {
	if v == media.Full {
		return `"` + id + `"`
	}
	return `"` + id + "-" + string(v) + `"`
}

// apiPhoto serves a stored photo (media.Full) or one of its small versions.
// An id that is not in media/ is a 404, whether it never existed, was never
// a valid id, or lies in the trash.
func (s *Server) apiPhoto(v media.Variant) func(c *call) (any, error) {
	return func(c *call) (any, error) {
		if s.media == nil {
			return nil, NewError(http.StatusServiceUnavailable, CodeUnavailable)
		}
		id := c.r.PathValue("id")
		f, err := s.media.Open(c.r.Context(), id, v)
		if errors.Is(err, media.ErrNotFound) {
			return nil, NewError(http.StatusNotFound, CodeNotFound)
		}
		if err != nil {
			return nil, err
		}
		defer f.Close()
		h := c.w.Header()
		h.Set("Content-Type", "image/jpeg")
		h.Set("Cache-Control", photoCacheControl)
		h.Set("ETag", photoETag(id, v))
		h.Set("Content-Disposition", photoDisposition)
		// ServeContent answers ranges, If-None-Match, If-Range and the
		// like; its few error answers are turned into the API's shape.
		http.ServeContent(&photoWriter{ResponseWriter: c.w}, c.r, "", f.ModTime, f)
		return answered{}, nil
	}
}

// photoWriter turns an error that http.ServeContent writes (plain text)
// into the API's JSON error, without the photo's headers.
type photoWriter struct {
	http.ResponseWriter
	failed bool
}

func (w *photoWriter) WriteHeader(status int) {
	if status < http.StatusBadRequest {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	w.failed = true
	code := CodeInternal
	switch status {
	case http.StatusRequestedRangeNotSatisfiable:
		code = CodeRangeNotSatisfiable
	case http.StatusPreconditionFailed:
		code = CodePreconditionFailed
	}
	h := w.Header()
	for _, k := range []string{"Content-Disposition", "ETag", "Last-Modified", "Content-Length", "Content-Encoding"} {
		h.Del(k)
	}
	h.Set("Content-Type", jsonContentType)
	h.Set("Cache-Control", "no-store")
	w.ResponseWriter.WriteHeader(status)
	_, _ = w.ResponseWriter.Write(append(errorBody(&Error{Status: status, Code: code}), '\n'))
}

func (w *photoWriter) Write(p []byte) (int, error) {
	if w.failed {
		return len(p), nil
	}
	return w.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach the connection.
func (w *photoWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// --- a person's photos -----------------------------------------------------------

type personPhotosJSON struct {
	// Rev is the revision the list was read at: the "rev" of a change
	// made from it.
	Rev int64 `json:"rev"`
	// Photos in their order; the first is the main one (main: true).
	Photos []tree.Photo `json:"photos"`
}

// GET /api/people/{id}/photos: the person's photos, main one first. The
// same list is in GET /api/people/{id}; this is the cheap way to refresh it.
func (s *Server) apiPersonPhotos(c *call) (any, error) {
	id := c.r.PathValue("id")
	var out personPhotosJSON
	found := false
	s.tree.View(func(t *tree.Tree, rev int64) {
		p, ok := t.Person(id)
		if !ok {
			return
		}
		found = true
		out.Rev, out.Photos = rev, p.Photos
	})
	if !found {
		return nil, NewError(http.StatusNotFound, CodeNotFound)
	}
	if out.Photos == nil {
		out.Photos = []tree.Photo{}
	}
	return out, nil
}

// photoInput is the body of the routes that name one photo of a person.
type photoInput struct {
	Rev   *int64 `json:"rev"`
	Photo string `json:"photo"`
}

// photoID checks the "photo" of a body: the form of an id.
func photoID(id string) error {
	if !media.ValidID(id) {
		return invalidField("photo")
	}
	return nil
}

// POST /api/people/{id}/photos: attach a stored photo (one just uploaded
// whose attachment failed, or one another person has already).
func (s *Server) apiAddPhoto(c *call, in *photoInput) (any, error) {
	if s.media == nil {
		return nil, NewError(http.StatusServiceUnavailable, CodeUnavailable)
	}
	if err := photoID(in.Photo); err != nil {
		return nil, err
	}
	if _, err := baseRev(in.Rev); err != nil {
		return nil, err
	}
	// Only a photo that is in media/: one in the trash is as unknown as one
	// that never existed (an undo brings that back, not an id).
	if !s.media.Exists(in.Photo) {
		return nil, NewError(http.StatusNotFound, CodeNotFound, "field", "photo")
	}
	id := c.r.PathValue("id")
	return s.apply(c, in.Rev, "", func(t *tree.Tree) (tree.ChangeSet, error) { return t.AddPhoto(id, in.Photo) })
}

// POST /api/people/{id}/photos/main: make one of the person's photos the
// main one (it moves to the front).
func (s *Server) apiMainPhoto(c *call, in *photoInput) (any, error) {
	if err := photoID(in.Photo); err != nil {
		return nil, err
	}
	id := c.r.PathValue("id")
	return s.apply(c, in.Rev, "", func(t *tree.Tree) (tree.ChangeSet, error) { return t.SetMainPhoto(id, in.Photo) })
}

// POST /api/people/{id}/photos/remove: the photo is no longer the person's.
// The file goes to the trash only when nobody else has it.
func (s *Server) apiRemovePhoto(c *call, in *photoInput) (any, error) {
	if err := photoID(in.Photo); err != nil {
		return nil, err
	}
	id := c.r.PathValue("id")
	return s.apply(c, in.Rev, "", func(t *tree.Tree) (tree.ChangeSet, error) { return t.RemovePhoto(id, in.Photo) })
}

// POST /api/people/{id}/photos/order: every photo of the person once, in
// the new order; the first becomes the main one.
type orderInput struct {
	Rev    *int64   `json:"rev"`
	Photos []string `json:"photos"`
}

func (s *Server) apiOrderPhotos(c *call, in *orderInput) (any, error) {
	for _, p := range in.Photos {
		if err := photoID(p); err != nil {
			return nil, invalidField("photos")
		}
	}
	id := c.r.PathValue("id")
	out, err := s.apply(c, in.Rev, "", func(t *tree.Tree) (tree.ChangeSet, error) { return t.OrderPhotos(id, in.Photos) })
	if errors.Is(err, tree.ErrInvalid) {
		return nil, invalidField("photos")
	}
	return out, err
}
