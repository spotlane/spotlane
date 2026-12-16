package ghcache

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/spotlane/spotlane/pkg/agentapi"
)

const (
	uploadWorkers  = 8
	uploadAttempts = 4
	upstreamBlock  = 32 << 20
)

type segment struct {
	path string
	off  int64
	size int64
}

type uploadState struct {
	stored  bool
	remote  bool
	entryID string
	size    int64
}

type upload struct {
	id          string
	ref         entryRef
	reservation string
	auth        string
	dir         string
	max         int64

	op sync.Mutex

	mu       sync.Mutex
	seq      int
	spooled  int64
	blocks   map[string]segment
	segments []segment
	st       uploadState
	etags    []string
	closed   bool
}

func (s *Server) newUpload(ref entryRef, res *agentapi.CacheReservation, auth string) (*upload, error) {
	id, err := randomID()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(s.spool, id)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, fmt.Errorf("ghcache: spool: %w", err)
	}
	u := &upload{id: id, ref: ref, reservation: res.ID, auth: auth, dir: dir, max: res.MaxBytes, blocks: map[string]segment{}}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uploads[id], s.byEntry[ref] = u, u
	delete(s.remote, ref)
	return u, nil
}

func (s *Server) drop(u *upload) {
	s.mu.Lock()
	delete(s.uploads, u.id)
	if s.byEntry[u.ref] == u {
		delete(s.byEntry, u.ref)
	}
	s.mu.Unlock()
	u.discard()
}

func (u *upload) state() uploadState {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.st
}

func (u *upload) set(fn func(*uploadState)) {
	u.mu.Lock()
	defer u.mu.Unlock()
	fn(&u.st)
}

func (u *upload) finish(entryID string) {
	u.set(func(st *uploadState) { st.entryID = entryID })
	u.discard()
}

func (u *upload) abandon() bool {
	st := u.state()
	return !st.remote && st.entryID == ""
}

func (u *upload) discard() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.closed, u.blocks, u.segments = true, map[string]segment{}, nil
	_ = os.RemoveAll(u.dir)
}

func (u *upload) putBlock(id string, body io.Reader, length int64) error {
	u.mu.Lock()
	if u.closed || u.st.stored || u.st.remote {
		u.mu.Unlock()
		return errors.New("ghcache: upload is closed")
	}
	if _, ok := u.blocks[id]; !ok && len(u.blocks) >= maxBlocks {
		u.mu.Unlock()
		return errTooLarge
	}
	room := u.max - u.spooled
	u.seq++
	path := filepath.Join(u.dir, strconv.Itoa(u.seq))
	u.mu.Unlock()
	if u.max > 0 && length > room {
		return errTooLarge
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("ghcache: spool: %w", err)
	}
	if u.max > 0 {
		body = io.LimitReader(body, room+1)
	}
	n, err := io.Copy(f, body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && length >= 0 && n != length {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("ghcache: spool: %w", err)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	old, replaced := u.blocks[id]
	total := u.spooled + n - old.size
	if u.closed || (u.max > 0 && total > u.max) {
		_ = os.Remove(path)
		return errTooLarge
	}
	if replaced {
		_ = os.Remove(old.path)
	}
	u.spooled, u.blocks[id] = total, segment{path: path, size: n}
	return nil
}

func (u *upload) assemble(ids []string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(ids) == 0 {
		return errors.New("ghcache: empty block list")
	}
	var off int64
	segs := make([]segment, 0, len(ids))
	for _, id := range ids {
		b, ok := u.blocks[id]
		if !ok {
			return fmt.Errorf("ghcache: unknown block %q", id)
		}
		b.off = off
		off += b.size
		segs = append(segs, b)
	}
	if off == 0 {
		return errors.New("ghcache: empty entry")
	}
	if u.max > 0 && off > u.max {
		return errTooLarge
	}
	u.segments, u.st.size = segs, off
	return nil
}

func (u *upload) open(off, size int64) *spoolReader {
	u.mu.Lock()
	defer u.mu.Unlock()
	return &spoolReader{segs: u.segments, off: off, left: size}
}

type spoolReader struct {
	segs []segment
	off  int64
	left int64
	f    *os.File
	end  int64
}

func (r *spoolReader) Read(p []byte) (int, error) {
	if r.left <= 0 {
		return 0, io.EOF
	}
	if r.f == nil {
		for len(r.segs) > 0 && r.segs[0].off+r.segs[0].size <= r.off {
			r.segs = r.segs[1:]
		}
		if len(r.segs) == 0 {
			return 0, io.ErrUnexpectedEOF
		}
		f, err := os.Open(r.segs[0].path)
		if err != nil {
			return 0, err
		}
		if _, err := f.Seek(r.off-r.segs[0].off, io.SeekStart); err != nil {
			_ = f.Close()
			return 0, err
		}
		r.f, r.end = f, r.segs[0].off+r.segs[0].size
	}
	n, err := r.f.Read(p[:min(int64(len(p)), r.left, r.end-r.off)])
	r.off += int64(n)
	r.left -= int64(n)
	if r.off == r.end {
		_ = r.f.Close()
		r.f, err = nil, nil
	}
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func (r *spoolReader) Close() error {
	if r.f == nil {
		return nil
	}
	f := r.f
	r.f, r.left = nil, 0
	return f.Close()
}

func parallel(ctx context.Context, workers, n int, do func(ctx context.Context, i int) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(workers, n) {
		wg.Go(func() {
			for i := range next {
				if err := do(ctx, i); err != nil {
					cancel(err)
					return
				}
			}
		})
	}
	for i := range n {
		select {
		case next <- i:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(next)
	wg.Wait()
	return context.Cause(ctx)
}

func (s *Server) uploadBucket(ctx context.Context, u *upload) error {
	size := u.state().size
	plan := func() (*agentapi.CacheUploadPlan, error) {
		p, err := guarded(s.brk, func() (*agentapi.CacheUploadPlan, error) {
			return s.opts.Backend.CacheUpload(ctx, agentapi.CacheUpload{Key: u.ref.key, Version: u.ref.version, Reservation: u.reservation, Size: size})
		})
		if err != nil {
			return nil, err
		}
		return p, checkPlan(p, size)
	}
	first, err := plan()
	if err != nil {
		return err
	}
	var (
		mu  sync.Mutex
		cur = first
	)
	etags := make([]string, len(first.Parts))
	err = parallel(ctx, uploadWorkers, len(first.Parts), func(ctx context.Context, i int) error {
		var last error
		for attempt := range uploadAttempts {
			mu.Lock()
			p := cur
			mu.Unlock()
			part := p.Parts[i]
			status, etag, err := s.put(ctx, part.Method, part.URL, part.Headers, u.open(part.Offset, part.Size), part.Size)
			if err == nil {
				etags[i] = etag
				return nil
			}
			last = err
			if status == http.StatusForbidden || status == http.StatusUnauthorized {
				mu.Lock()
				if cur == p {
					np, err := plan()
					if err == nil && len(np.Parts) != len(first.Parts) {
						err = errors.New("ghcache: upload plan changed")
					}
					if err != nil {
						mu.Unlock()
						return err
					}
					cur = np
				}
				mu.Unlock()
			}
			if err := s.pause(ctx, attempt); err != nil {
				return err
			}
		}
		return last
	})
	if err != nil {
		return err
	}
	u.mu.Lock()
	u.etags, u.st.stored = etags, true
	u.mu.Unlock()
	return nil
}

func checkPlan(p *agentapi.CacheUploadPlan, size int64) error {
	var off int64
	for _, part := range p.Parts {
		if part.Offset != off || part.Size <= 0 || part.URL == "" {
			return errors.New("ghcache: invalid upload plan")
		}
		off += part.Size
	}
	if off != size {
		return fmt.Errorf("ghcache: upload plan covers %d of %d bytes", off, size)
	}
	return nil
}

func (s *Server) pause(ctx context.Context, attempt int) error {
	t := time.NewTimer(s.opts.RetryDelay << attempt)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Server) put(ctx context.Context, method, target string, headers map[string]string, body io.ReadCloser, size int64) (int, string, error) {
	if method == "" {
		method = http.MethodPut
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		_ = body.Close()
		return 0, "", redact(err)
	}
	req.ContentLength = size
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return 0, "", redact(err)
	}
	defer drain(resp.Body)
	if resp.StatusCode/100 != 2 {
		return resp.StatusCode, "", fmt.Errorf("ghcache: storage upload status %d", resp.StatusCode)
	}
	return resp.StatusCode, resp.Header.Get("ETag"), nil
}

func redact(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("ghcache: storage %s: %w", ue.Op, ue.Err)
	}
	return err
}

func (s *Server) uploadUpstream(ctx context.Context, u *upload) error {
	s.abort(ctx, u)
	target, err := s.upstreamURL(servicePath + "CreateCacheEntry")
	if err != nil {
		return err
	}
	body, err := json.Marshal(createRequest{Key: u.ref.key, Version: u.ref.version})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", u.auth)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.http.Do(req)
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxRPCBody))
	drain(resp.Body)
	if err != nil {
		return err
	}
	var out createResponse
	if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &out) != nil || !out.OK || out.UploadURL == "" {
		return fmt.Errorf("ghcache: GitHub refused the cache entry: status %d %s", resp.StatusCode, out.Message)
	}
	dst, err := url.Parse(out.UploadURL)
	if err != nil {
		return errors.New("ghcache: GitHub returned an invalid upload URL")
	}
	with := func(k, v, id string) string {
		c := *dst
		q := c.Query()
		q.Set(k, v)
		if id != "" {
			q.Set("blockid", id)
		}
		c.RawQuery = q.Encode()
		return c.String()
	}
	attempts := func(ctx context.Context, do func() error) error {
		var last error
		for attempt := range uploadAttempts {
			if last = do(); last == nil {
				return nil
			}
			if err := s.pause(ctx, attempt); err != nil {
				return err
			}
		}
		return last
	}
	size := u.state().size
	count := int((size + upstreamBlock - 1) / upstreamBlock)
	var list bytes.Buffer
	list.WriteString(xml.Header + "<BlockList>")
	for i := range count {
		fmt.Fprintf(&list, "<Latest>%s</Latest>", upstreamBlockID(i))
	}
	list.WriteString("</BlockList>")
	err = parallel(ctx, uploadWorkers, count, func(ctx context.Context, i int) error {
		off := int64(i) * upstreamBlock
		n := min(upstreamBlock, size-off)
		return attempts(ctx, func() error {
			_, _, err := s.put(ctx, http.MethodPut, with("comp", "block", upstreamBlockID(i)), nil, u.open(off, n), n)
			return err
		})
	})
	if err != nil {
		return err
	}
	err = attempts(ctx, func() error {
		_, _, err := s.put(ctx, http.MethodPut, with("comp", "blocklist", ""), map[string]string{"Content-Type": "application/xml"}, io.NopCloser(bytes.NewReader(list.Bytes())), int64(list.Len()))
		return err
	})
	if err != nil {
		return err
	}
	u.set(func(st *uploadState) { st.stored, st.remote = false, true })
	u.discard()
	return nil
}

func upstreamBlockID(i int) string {
	return base64.StdEncoding.EncodeToString(fmt.Appendf(nil, "spotlane-%08d", i))
}
