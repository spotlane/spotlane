package ghcache

import (
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	storageVersion = "2021-12-02"
	maxBlockList   = 16 << 20
	maxBlocks      = 50000
)

var errTooLarge = errors.New("ghcache: entry exceeds the maximum size")

type blockList struct {
	XMLName xml.Name `xml:"BlockList"`
	Refs    []struct {
		XMLName xml.Name
		ID      string `xml:",chardata"`
	} `xml:",any"`
}

func (s *Server) blobURL(id string) string {
	return s.URL() + blobAccount + "/" + blobBox + "/" + id
}

func (s *Server) blob(w http.ResponseWriter, r *http.Request, id string) {
	if rid, err := randomID(); err == nil {
		w.Header().Set("x-ms-request-id", rid[:32])
	}
	w.Header().Set("x-ms-version", storageVersion)
	s.mu.Lock()
	u, d := s.uploads[id], s.downloads[id]
	s.mu.Unlock()
	switch {
	case d != nil && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		s.serveDownload(w, r, d)
	case u != nil && r.Method == http.MethodPut:
		s.serveUpload(w, r, u)
	case u != nil || d != nil:
		blobError(w, http.StatusMethodNotAllowed, "UnsupportedHttpVerb")
	default:
		blobError(w, http.StatusNotFound, "BlobNotFound")
	}
}

func (s *Server) serveUpload(w http.ResponseWriter, r *http.Request, u *upload) {
	switch comp := r.URL.Query().Get("comp"); comp {
	case "block":
		id := r.URL.Query().Get("blockid")
		if raw, err := base64.StdEncoding.DecodeString(id); err != nil || len(raw) == 0 || len(raw) > 64 {
			blobError(w, http.StatusBadRequest, "InvalidQueryParameterValue")
			return
		}
		if err := u.putBlock(id, r.Body, r.ContentLength); err != nil {
			s.spoolError(w, r, u, err)
			return
		}
		created(w, "")
	case "blocklist":
		raw, err := io.ReadAll(io.LimitReader(r.Body, maxBlockList))
		var list blockList
		if err != nil || xml.Unmarshal(raw, &list) != nil {
			blobError(w, http.StatusBadRequest, "InvalidXmlDocument")
			return
		}
		ids := make([]string, 0, len(list.Refs))
		for _, b := range list.Refs {
			ids = append(ids, strings.TrimSpace(b.ID))
		}
		s.store(w, r, u, ids)
	case "":
		if t := r.Header.Get("x-ms-blob-type"); !strings.EqualFold(t, "BlockBlob") {
			blobError(w, http.StatusBadRequest, "InvalidBlobType")
			return
		}
		const single = "c2luZ2xl"
		if err := u.putBlock(single, r.Body, r.ContentLength); err != nil {
			s.spoolError(w, r, u, err)
			return
		}
		s.store(w, r, u, []string{single})
	default:
		blobError(w, http.StatusBadRequest, "InvalidQueryParameterValue")
	}
}

func (s *Server) spoolError(w http.ResponseWriter, r *http.Request, u *upload, err error) {
	if r.Context().Err() != nil || errors.Is(err, io.ErrUnexpectedEOF) {
		blobError(w, http.StatusBadRequest, "IncompleteBody")
		return
	}
	s.log.Warn("cache upload could not be spooled", "key", u.ref.key, "err", err)
	if errors.Is(err, errTooLarge) {
		blobError(w, http.StatusRequestEntityTooLarge, "RequestBodyTooLarge")
		return
	}
	blobError(w, http.StatusInsufficientStorage, "InsufficientStorage")
}

func (s *Server) store(w http.ResponseWriter, r *http.Request, u *upload, ids []string) {
	u.op.Lock()
	defer u.op.Unlock()
	if st := u.state(); st.stored || st.remote || st.entryID != "" {
		created(w, u.id)
		return
	}
	if err := u.assemble(ids); err != nil {
		s.log.Warn("cache block list rejected", "key", u.ref.key, "err", err)
		blobError(w, http.StatusBadRequest, "InvalidBlockList")
		return
	}
	err := s.uploadBucket(r.Context(), u)
	if err == nil {
		created(w, u.id)
		return
	}
	if r.Context().Err() != nil {
		return
	}
	s.fallback("save", u.ref, err)
	if err := s.uploadUpstream(r.Context(), u); err != nil {
		s.log.Warn("cache save failed in the bucket and at GitHub", "key", u.ref.key, "err", err)
		s.drop(u)
		blobError(w, http.StatusForbidden, "AuthorizationFailure")
		return
	}
	created(w, u.id)
}

func created(w http.ResponseWriter, etag string) {
	h := w.Header()
	if etag != "" {
		h.Set("ETag", `"`+etag+`"`)
		h.Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
	}
	h.Set("x-ms-request-server-encrypted", "true")
	h.Set("Content-Length", "0")
	w.WriteHeader(http.StatusCreated)
}

func blobError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("x-ms-error-code", code)
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="utf-8"?><Error><Code>%s</Code><Message>%s</Message></Error>`, code, code)
}

func parseRange(h http.Header, size int64) (off, n int64, partial bool, err error) {
	v := h.Get("x-ms-range")
	if v == "" {
		v = h.Get("Range")
	}
	if v == "" {
		return 0, size, false, nil
	}
	bad := errors.New("ghcache: unsatisfiable range")
	spec, ok := strings.CutPrefix(v, "bytes=")
	a, b, dash := strings.Cut(spec, "-")
	if !ok || !dash || strings.Contains(b, ",") {
		return 0, 0, false, bad
	}
	if a == "" {
		tail, err := strconv.ParseInt(b, 10, 64)
		if err != nil || tail <= 0 || size == 0 {
			return 0, 0, false, bad
		}
		tail = min(tail, size)
		return size - tail, tail, true, nil
	}
	first, err := strconv.ParseInt(a, 10, 64)
	if err != nil || first < 0 || first >= size {
		return 0, 0, false, bad
	}
	last := size - 1
	if b != "" {
		if last, err = strconv.ParseInt(b, 10, 64); err != nil || last < first {
			return 0, 0, false, bad
		}
		last = min(last, size-1)
	}
	return first, last - first + 1, true, nil
}
