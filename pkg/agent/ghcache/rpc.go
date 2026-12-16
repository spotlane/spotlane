package ghcache

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"

	"github.com/spotlane/spotlane/pkg/agentapi"
)

type createRequest struct {
	Key     string `json:"key"`
	Version string `json:"version"`
}

type createResponse struct {
	OK        bool   `json:"ok"`
	UploadURL string `json:"signed_upload_url"`
	Message   string `json:"message"`
}

type finalizeRequest struct {
	Key       string   `json:"key"`
	SizeBytes flexible `json:"size_bytes"`
	Version   string   `json:"version"`
}

type finalizeResponse struct {
	OK      bool   `json:"ok"`
	EntryID string `json:"entry_id"`
	Message string `json:"message"`
}

type lookupRequest struct {
	Key         string   `json:"key"`
	RestoreKeys []string `json:"restore_keys"`
	Version     string   `json:"version"`
}

type lookupResponse struct {
	OK          bool   `json:"ok"`
	DownloadURL string `json:"signed_download_url"`
	MatchedKey  string `json:"matched_key"`
}

type flexible int64

func (f *flexible) UnmarshalJSON(b []byte) error {
	n, err := strconv.ParseInt(string(bytes.Trim(b, `"`)), 10, 64)
	if err != nil {
		return fmt.Errorf("ghcache: size_bytes: %w", err)
	}
	*f = flexible(n)
	return nil
}

func (s *Server) rpc(w http.ResponseWriter, r *http.Request, method string) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRPCBody+1))
	if err != nil {
		return
	}
	if len(body) > maxRPCBody {
		twirpError(w, http.StatusBadRequest, "malformed", "request too large")
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	switch method {
	case "CreateCacheEntry":
		s.create(w, r, body)
	case "FinalizeCacheEntryUpload":
		s.finalize(w, r, body)
	case "GetCacheEntryDownloadURL":
		s.lookup(w, r, body)
	default:
		s.forward(w, r)
	}
}

func (s *Server) create(w http.ResponseWriter, r *http.Request, body []byte) {
	var in createRequest
	if json.Unmarshal(body, &in) != nil || in.Key == "" || in.Version == "" {
		s.forward(w, r)
		return
	}
	ref := entryRef{in.Key, in.Version}
	res, err := guarded(s.brk, func() (*agentapi.CacheReservation, error) {
		return s.opts.Backend.CacheReserve(r.Context(), agentapi.CacheReserve(in))
	})
	if errors.Is(err, ErrExists) {
		twirpError(w, http.StatusConflict, "already_exists", "cache entry with the same key, version, and scope already exists")
		return
	}
	var u *upload
	if err == nil {
		if u, err = s.newUpload(ref, res, r.Header.Get("Authorization")); err != nil {
			s.releaseReservation(r.Context(), ref, res.ID)
		}
	}
	if err != nil {
		s.fallback("save", ref, err)
		s.mu.Lock()
		s.remote[ref] = true
		s.mu.Unlock()
		s.forward(w, r)
		return
	}
	writeJSON(w, http.StatusOK, createResponse{OK: true, UploadURL: s.blobURL(u.id)})
}

func (s *Server) finalize(w http.ResponseWriter, r *http.Request, body []byte) {
	var in finalizeRequest
	if json.Unmarshal(body, &in) != nil {
		s.forward(w, r)
		return
	}
	ref := entryRef{in.Key, in.Version}
	s.mu.Lock()
	u := s.byEntry[ref]
	if s.remote[ref] {
		u = nil
	}
	s.mu.Unlock()
	if u == nil {
		s.forward(w, r)
		return
	}
	u.op.Lock()
	defer u.op.Unlock()
	st := u.state()
	switch {
	case st.entryID != "":
		writeJSON(w, http.StatusOK, finalizeResponse{OK: true, EntryID: st.entryID})
		return
	case st.remote:
		s.forward(w, r)
		return
	case !st.stored:
		twirpError(w, http.StatusBadRequest, "failed_precondition", "cache entry has no uploaded content")
		return
	case st.size != int64(in.SizeBytes):
		s.drop(u)
		s.abort(r.Context(), u)
		twirpError(w, http.StatusBadRequest, "invalid_argument", fmt.Sprintf("uploaded %d bytes but size_bytes is %d", st.size, int64(in.SizeBytes)))
		return
	}
	done, err := guarded(s.brk, func() (*agentapi.CacheCommitted, error) {
		return s.opts.Backend.CacheCommit(r.Context(), agentapi.CacheCommit{Key: in.Key, Version: in.Version, Reservation: u.reservation, ETags: u.etags})
	})
	if errors.Is(err, ErrExists) {
		s.drop(u)
		twirpError(w, http.StatusConflict, "already_exists", "cache entry with the same key, version, and scope already exists")
		return
	}
	if err != nil {
		s.fallback("save", ref, err)
		if err := s.uploadUpstream(r.Context(), u); err != nil {
			s.log.Warn("cache save failed in the bucket and at GitHub", "key", in.Key, "err", err)
			s.drop(u)
			twirpError(w, http.StatusBadRequest, "failed_precondition", "cache entry could not be saved")
			return
		}
		s.forward(w, r)
		return
	}
	u.finish(done.EntryID)
	s.stats.Saved.Add(1)
	s.stats.BytesWritten.Add(st.size)
	s.log.Info("cache saved", "key", in.Key, "bytes", st.size)
	writeJSON(w, http.StatusOK, finalizeResponse{OK: true, EntryID: done.EntryID})
}

func (s *Server) lookup(w http.ResponseWriter, r *http.Request, body []byte) {
	var in lookupRequest
	if json.Unmarshal(body, &in) != nil || in.Key == "" || in.Version == "" {
		s.forward(w, r)
		return
	}
	ref := entryRef{in.Key, in.Version}
	restore := slices.DeleteFunc(slices.Clone(in.RestoreKeys), func(k string) bool { return k == in.Key || k == "" })
	e, err := guarded(s.brk, func() (*agentapi.CacheEntry, error) {
		return s.opts.Backend.CacheLookup(r.Context(), agentapi.CacheLookup{Key: in.Key, RestoreKeys: restore, Version: in.Version})
	})
	if err != nil {
		s.fallback("restore", ref, err)
		s.forward(w, r)
		return
	}
	if !e.Found {
		s.stats.Misses.Add(1)
		s.forward(w, r)
		return
	}
	id, err := randomID()
	if err != nil {
		s.forward(w, r)
		return
	}
	d := &download{ref: entryRef{e.Key, in.Version}, entryID: e.EntryID, size: e.Size, url: e.URL, at: s.opts.Now()}
	s.mu.Lock()
	s.downloads[id] = d
	s.mu.Unlock()
	s.stats.Hits.Add(1)
	s.log.Info("cache hit", "key", in.Key, "matched", e.Key, "bytes", e.Size)
	writeJSON(w, http.StatusOK, lookupResponse{OK: true, DownloadURL: s.blobURL(id), MatchedKey: e.Key})
}

func (s *Server) fallback(op string, ref entryRef, err error) {
	s.stats.Fallbacks.Add(1)
	s.log.Warn("cache falls back to GitHub", "op", op, "key", ref.key, "err", err)
}

func (s *Server) abort(ctx context.Context, u *upload) {
	s.releaseReservation(ctx, u.ref, u.reservation)
}

func (s *Server) releaseReservation(ctx context.Context, ref entryRef, id string) {
	if err := s.opts.Backend.CacheAbort(ctx, agentapi.CacheCommit{Key: ref.key, Version: ref.version, Reservation: id}); err != nil {
		s.log.Debug("cache reservation not released", "key", ref.key, "err", err)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func twirpError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]string{"code": code, "msg": msg})
}
