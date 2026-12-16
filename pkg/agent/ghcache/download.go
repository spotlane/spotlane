package ghcache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/spotlane/spotlane/pkg/agentapi"
)

const (
	readChunk        = 8 << 20
	readWindow       = 8
	readAheadChunks  = 24
	downloadAttempts = 4
)

var errChanged = errors.New("ghcache: cache entry changed or expired")

type download struct {
	ref     entryRef
	entryID string
	size    int64
	at      time.Time

	mu   sync.Mutex
	url  string
	etag string
}

func (d *download) current() (string, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.url, d.etag
}

func (s *Server) refresh(ctx context.Context, d *download, stale string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.url != stale {
		return nil
	}
	e, err := guarded(s.brk, func() (*agentapi.CacheEntry, error) {
		return s.opts.Backend.CacheLookup(ctx, agentapi.CacheLookup{Key: d.ref.key, Version: d.ref.version})
	})
	if err != nil {
		return err
	}
	if !e.Found || e.EntryID != d.entryID || e.Size != d.size {
		return errChanged
	}
	d.url = e.URL
	return nil
}

type chunk struct {
	data  []byte
	err   error
	ahead bool
}

func (s *Server) serveDownload(w http.ResponseWriter, r *http.Request, d *download) {
	off, n, partial, err := parseRange(r.Header, d.size)
	if err != nil {
		w.Header().Set("Content-Range", "bytes */"+strconv.FormatInt(d.size, 10))
		blobError(w, http.StatusRequestedRangeNotSatisfiable, "InvalidRange")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	header := func() {
		h := w.Header()
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Length", strconv.FormatInt(n, 10))
		h.Set("Accept-Ranges", "bytes")
		h.Set("ETag", `"`+d.entryID+`"`)
		h.Set("Last-Modified", d.at.UTC().Format(http.TimeFormat))
		h.Set("x-ms-blob-type", "BlockBlob")
		if partial {
			h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", off, off+n-1, d.size))
			w.WriteHeader(http.StatusPartialContent)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
	if r.Method == http.MethodHead {
		header()
		return
	}
	var queue []chan chunk
	next := off
	end := off + n
	fetch := func(ahead bool) {
		size := min(int64(readChunk), end-next)
		at := next
		next += size
		c := make(chan chunk, 1)
		queue = append(queue, c)
		go func() {
			data, err := s.fetchRange(ctx, d, at, size)
			c <- chunk{data: data, err: err, ahead: ahead}
		}()
	}
	defer func() {
		cancel()
		for _, c := range queue {
			if (<-c).ahead {
				<-s.ahead
			}
		}
	}()
	started := false
	for next < end || len(queue) > 0 {
		if len(queue) == 0 {
			fetch(false)
		}
	fill:
		for len(queue) < readWindow && next < end {
			select {
			case s.ahead <- struct{}{}:
				fetch(true)
			default:
				break fill
			}
		}
		c := <-queue[0]
		queue = queue[1:]
		if c.err == nil && !started {
			header()
			started = true
		}
		if c.err == nil {
			_, c.err = w.Write(c.data)
			s.stats.BytesRead.Add(int64(len(c.data)))
		}
		if c.ahead {
			<-s.ahead
		}
		if c.err == nil {
			continue
		}
		if r.Context().Err() == nil {
			s.log.Warn("cache download failed", "key", d.ref.key, "err", c.err)
		}
		if started {
			panic(http.ErrAbortHandler)
		}
		blobError(w, http.StatusNotFound, "BlobNotFound")
		return
	}
}

func (s *Server) fetchRange(ctx context.Context, d *download, off, size int64) ([]byte, error) {
	var last error
	for attempt := range downloadAttempts {
		u, etag := d.current()
		data, status, err := s.getRange(ctx, d, u, etag, off, size)
		if err == nil {
			return data, nil
		}
		last = err
		switch status {
		case http.StatusForbidden, http.StatusUnauthorized, http.StatusBadRequest:
			if err := s.refresh(ctx, d, u); err != nil {
				return nil, err
			}
		case http.StatusNotFound, http.StatusPreconditionFailed:
			return nil, fmt.Errorf("%w: %w", errChanged, err)
		}
		if attempt+1 < downloadAttempts {
			if err := s.pause(ctx, attempt); err != nil {
				return nil, err
			}
		}
	}
	return nil, last
}

func (s *Server) getRange(ctx context.Context, d *download, target, etag string, off, size int64) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, 0, redact(err)
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", off, off+size-1))
	req.Header.Set("Accept-Encoding", "identity")
	if etag != "" {
		req.Header.Set("If-Match", etag)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, 0, redact(err)
	}
	defer drain(resp.Body)
	whole := resp.StatusCode == http.StatusOK && off == 0 && size == d.size
	if resp.StatusCode != http.StatusPartialContent && !whole {
		return nil, resp.StatusCode, fmt.Errorf("ghcache: storage download status %d", resp.StatusCode)
	}
	if got := resp.Header.Get("ETag"); got != "" {
		d.mu.Lock()
		if d.etag == "" {
			d.etag = got
		}
		same := d.etag == got
		d.mu.Unlock()
		if !same {
			return nil, http.StatusPreconditionFailed, errChanged
		}
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(resp.Body, data); err != nil {
		return nil, 0, redact(err)
	}
	return data, resp.StatusCode, nil
}
