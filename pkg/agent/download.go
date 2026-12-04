package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spotlane/spotlane/pkg/agent/archive"
	"github.com/spotlane/spotlane/pkg/agent/retry"
)

var ErrChecksumMismatch = errors.New("agent: runner archive checksum mismatch")

const (
	DefaultMaxDownloadBytes      int64 = 4 << 30
	DefaultDownloadTimeout             = 30 * time.Minute
	DefaultDownloadHeaderTimeout       = time.Minute
)

func NewDownloadClient(headerTimeout time.Duration) *http.Client {
	if headerTimeout <= 0 {
		headerTimeout = DefaultDownloadHeaderTimeout
	}
	return &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   30 * time.Second,
		ResponseHeaderTimeout: headerTimeout,
		ExpectContinueTimeout: time.Second,
		IdleConnTimeout:       90 * time.Second,
		ForceAttemptHTTP2:     true,
	}}
}

type Downloader struct {
	HTTP          *http.Client
	CacheDir      string
	Logger        *slog.Logger
	Retry         retry.Policy
	TempDir       string
	MaxBytes      int64
	MaxExtracted  int64
	Timeout       time.Duration
	HeaderTimeout time.Duration
}

func (d *Downloader) Fetch(ctx context.Context, rawURL, wantSHA256, dest string) error {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("agent: runner url %q not supported", rawURL)
	}
	want, err := hex.DecodeString(strings.TrimSpace(wantSHA256))
	if err != nil || len(want) != sha256.Size {
		return fmt.Errorf("agent: runner sha256 %q is not a hex sha256 digest", wantSHA256)
	}
	if f := d.cached(want); f != nil {
		defer func() { _ = f.Close() }()
		return archive.Extract(f, dest, d.MaxExtracted)
	}
	if d.HTTP == nil {
		d.HTTP = NewDownloadClient(d.HeaderTimeout)
	}
	timeout := d.Timeout
	if timeout <= 0 {
		timeout = DefaultDownloadTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tmp, err := os.CreateTemp(d.TempDir, "spotlane-runner-*")
	if err != nil {
		return fmt.Errorf("agent: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	defer func() { _ = tmp.Close() }()

	var sum []byte
	err = d.Retry.Do(ctx, func(ctx context.Context) error {
		if err := tmp.Truncate(0); err != nil {
			return retry.Permanent(fmt.Errorf("agent: %w", err))
		}
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			return retry.Permanent(fmt.Errorf("agent: %w", err))
		}
		s, err := d.get(ctx, u.String(), tmp)
		sum = s
		return err
	})
	if err != nil {
		return err
	}
	if !bytes.Equal(sum, want) {
		return fmt.Errorf("%w: got %x want %x", ErrChecksumMismatch, sum, want)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("agent: %w", err)
	}
	return archive.ExtractFile(tmp.Name(), dest, d.MaxExtracted)
}

func (d *Downloader) cached(want []byte) *os.File {
	if d.CacheDir == "" {
		return nil
	}
	log := d.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	p := filepath.Join(d.CacheDir, hex.EncodeToString(want))
	f, err := os.Open(p)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Warn("runner cache unreadable", "path", p, "err", err)
		}
		return nil
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		_ = f.Close()
		log.Warn("runner cache entry is not a regular file", "path", p)
		return nil
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		_ = f.Close()
		log.Warn("runner cache unreadable", "path", p, "err", err)
		return nil
	}
	if sum := h.Sum(nil); !bytes.Equal(sum, want) {
		_ = f.Close()
		log.Warn("runner cache checksum mismatch, downloading", "path", p, "got", hex.EncodeToString(sum))
		return nil
	}
	log.Info("runner archive from cache", "path", p)
	return f
}

func (d *Downloader) get(ctx context.Context, u string, w io.Writer) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, retry.Permanent(fmt.Errorf("agent: %w", err))
	}
	resp, err := d.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("agent: runner download: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		err := fmt.Errorf("agent: runner download: status %d", resp.StatusCode)
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusRequestTimeout {
			return nil, err
		}
		return nil, retry.Permanent(err)
	}
	limit := d.MaxBytes
	if limit <= 0 {
		limit = DefaultMaxDownloadBytes
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("agent: runner download: %w", err)
	}
	if n > limit {
		return nil, retry.Permanent(fmt.Errorf("agent: runner download exceeds %d bytes", limit))
	}
	return h.Sum(nil), nil
}
