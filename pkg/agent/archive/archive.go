package archive

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

var (
	ErrUnsafePath    = errors.New("archive: unsafe path")
	ErrUnknownFormat = errors.New("archive: unknown format")
	ErrTooLarge      = errors.New("archive: extracted size exceeds limit")
)

const DefaultMaxBytes int64 = 8 << 30

var (
	magicGzip = []byte{0x1f, 0x8b}
	magicZip  = []byte("PK\x03\x04")
)

func ExtractFile(src, dest string, maxBytes int64) error {
	f, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("archive: %w", err)
	}
	defer func() { _ = f.Close() }()
	return Extract(f, dest, maxBytes)
}

func Extract(f *os.File, dest string, maxBytes int64) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("archive: %w", err)
	}
	head := make([]byte, 4)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("archive: %w", err)
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return fmt.Errorf("archive: %w", err)
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return fmt.Errorf("archive: %w", err)
	}
	defer func() { _ = root.Close() }()
	switch {
	case bytes.HasPrefix(head, magicGzip):
		return ExtractTarGz(bufio.NewReader(f), root, maxBytes)
	case bytes.HasPrefix(head, magicZip):
		st, err := f.Stat()
		if err != nil {
			return fmt.Errorf("archive: %w", err)
		}
		return ExtractZip(f, st.Size(), root, maxBytes)
	default:
		return ErrUnknownFormat
	}
}

func localName(name string) (string, error) {
	clean := strings.TrimPrefix(name, "./")
	if clean == "" || clean == "." {
		return "", nil
	}
	if strings.Contains(clean, "\\") || strings.ContainsRune(clean, 0) {
		return "", fmt.Errorf("%w: %q", ErrUnsafePath, name)
	}
	native := filepath.FromSlash(clean)
	if !filepath.IsLocal(native) {
		return "", fmt.Errorf("%w: %q", ErrUnsafePath, name)
	}
	return filepath.Clean(native), nil
}

func linkTarget(name, target string) error {
	if target == "" || strings.Contains(target, "\\") || path.IsAbs(target) || filepath.IsAbs(target) {
		return fmt.Errorf("%w: link %q -> %q", ErrUnsafePath, name, target)
	}
	joined := path.Join(path.Dir(filepath.ToSlash(name)), target)
	if !filepath.IsLocal(filepath.FromSlash(joined)) {
		return fmt.Errorf("%w: link %q -> %q", ErrUnsafePath, name, target)
	}
	return nil
}

type budget struct{ left int64 }

func (b *budget) copy(dst io.Writer, src io.Reader) error {
	n, err := io.Copy(dst, io.LimitReader(src, b.left+1))
	b.left -= n
	if err != nil {
		return fmt.Errorf("archive: %w", err)
	}
	if b.left < 0 {
		return ErrTooLarge
	}
	return nil
}

func writeFile(root *os.Root, name string, mode fs.FileMode, src io.Reader, b *budget) error {
	if dir := filepath.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("archive: %w", err)
		}
	}
	perm := mode.Perm() | 0o200
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return fmt.Errorf("archive: %w", err)
	}
	if err := b.copy(f, src); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("archive: %w", err)
	}
	return nil
}

func ExtractTarGz(r io.Reader, root *os.Root, maxBytes int64) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("archive: %w", err)
	}
	defer func() { _ = gz.Close() }()
	return ExtractTar(gz, root, maxBytes)
}

func ExtractTar(r io.Reader, root *os.Root, maxBytes int64) error {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	b := &budget{left: maxBytes}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("archive: %w", err)
		}
		name, err := localName(h.Name)
		if err != nil {
			return err
		}
		if name == "" {
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(name, h.FileInfo().Mode().Perm()|0o700); err != nil {
				return fmt.Errorf("archive: %w", err)
			}
		case tar.TypeReg:
			if err := writeFile(root, name, h.FileInfo().Mode(), tr, b); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := linkTarget(name, h.Linkname); err != nil {
				return err
			}
			if dir := filepath.Dir(name); dir != "." {
				if err := root.MkdirAll(dir, 0o755); err != nil {
					return fmt.Errorf("archive: %w", err)
				}
			}
			if err := root.Symlink(filepath.FromSlash(h.Linkname), name); err != nil {
				return fmt.Errorf("archive: %w", err)
			}
		case tar.TypeLink:
			old, err := localName(h.Linkname)
			if err != nil || old == "" {
				return fmt.Errorf("%w: hardlink %q -> %q", ErrUnsafePath, h.Name, h.Linkname)
			}
			if err := root.Link(old, name); err != nil {
				return fmt.Errorf("archive: %w", err)
			}
		case tar.TypeXGlobalHeader, tar.TypeXHeader:
		default:
			return fmt.Errorf("%w: unsupported entry type %q for %q", ErrUnsafePath, h.Typeflag, h.Name)
		}
	}
}

func ExtractZip(r io.ReaderAt, size int64, root *os.Root, maxBytes int64) error {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	b := &budget{left: maxBytes}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return fmt.Errorf("archive: %w", err)
	}
	for _, f := range zr.File {
		if _, err := localName(f.Name); err != nil {
			return err
		}
	}
	for _, f := range zr.File {
		name, _ := localName(f.Name)
		if name == "" {
			continue
		}
		mode := f.Mode()
		switch {
		case mode.IsDir():
			if err := root.MkdirAll(name, mode.Perm()|0o700); err != nil {
				return fmt.Errorf("archive: %w", err)
			}
		case mode&fs.ModeSymlink != 0:
			rc, err := f.Open()
			if err != nil {
				return fmt.Errorf("archive: %w", err)
			}
			target, err := io.ReadAll(io.LimitReader(rc, 4096))
			_ = rc.Close()
			if err != nil {
				return fmt.Errorf("archive: %w", err)
			}
			if err := linkTarget(name, string(target)); err != nil {
				return err
			}
			if dir := filepath.Dir(name); dir != "." {
				if err := root.MkdirAll(dir, 0o755); err != nil {
					return fmt.Errorf("archive: %w", err)
				}
			}
			if err := root.Symlink(filepath.FromSlash(string(target)), name); err != nil {
				return fmt.Errorf("archive: %w", err)
			}
		case mode.IsRegular():
			rc, err := f.Open()
			if err != nil {
				return fmt.Errorf("archive: %w", err)
			}
			perm := mode
			if perm.Perm() == 0 {
				perm = 0o644
			}
			err = writeFile(root, name, perm, rc, b)
			_ = rc.Close()
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("%w: unsupported entry mode %s for %q", ErrUnsafePath, mode, f.Name)
		}
	}
	return nil
}
