package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

type entry struct {
	name   string
	body   string
	link   string
	dir    bool
	mode   int64
	hard   bool
	device bool
}

func tarGz(t *testing.T, entries []entry) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0o644}
		if e.mode != 0 {
			h.Mode = e.mode
		}
		switch {
		case e.dir:
			h.Typeflag, h.Mode = tar.TypeDir, 0o755
		case e.hard:
			h.Typeflag, h.Linkname = tar.TypeLink, e.link
		case e.link != "":
			h.Typeflag, h.Linkname = tar.TypeSymlink, e.link
		case e.device:
			h.Typeflag = tar.TypeChar
		default:
			h.Typeflag, h.Size = tar.TypeReg, int64(len(e.body))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			tw.Write([]byte(e.body))
		}
	}
	tw.Close()
	gz.Close()
	p := filepath.Join(t.TempDir(), "a.tar.gz")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func zipFile(t *testing.T, entries []entry) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		switch {
		case e.dir:
			h.SetMode(fs.ModeDir | 0o755)
		case e.link != "":
			h.SetMode(fs.ModeSymlink | 0o777)
		default:
			h.SetMode(0o644)
			if e.mode != 0 {
				h.SetMode(fs.FileMode(e.mode))
			}
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if e.link != "" {
			w.Write([]byte(e.link))
		} else if !e.dir {
			w.Write([]byte(e.body))
		}
	}
	zw.Close()
	p := filepath.Join(t.TempDir(), "a.zip")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestExtractTarGz(t *testing.T) {
	src := tarGz(t, []entry{
		{name: "./", dir: true},
		{name: "bin/", dir: true},
		{name: "bin/run.sh", body: "#!/bin/sh\n", mode: 0o755},
		{name: "config.sh", body: "cfg"},
		{name: "nested/deep/file.txt", body: "deep"},
		{name: "bin/link", link: "../config.sh"},
		{name: "hard.sh", link: "config.sh", hard: true},
	})
	dest := filepath.Join(t.TempDir(), "work")
	if err := ExtractFile(src, dest, 0); err != nil {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(dest, "nested/deep/file.txt")) != "deep" || readFile(t, filepath.Join(dest, "hard.sh")) != "cfg" {
		t.Fatal("content mismatch")
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(filepath.Join(dest, "bin/run.sh"))
		if err != nil || st.Mode().Perm()&0o100 == 0 {
			t.Fatalf("exec bit lost: %v %v", st.Mode(), err)
		}
		if readFile(t, filepath.Join(dest, "bin/link")) != "cfg" {
			t.Fatal("symlink not extracted")
		}
	}
}

func TestExtractZip(t *testing.T) {
	src := zipFile(t, []entry{
		{name: "bin/", dir: true},
		{name: "bin/run.cmd", body: "@echo off"},
		{name: "a/b/c.txt", body: "c"},
	})
	dest := t.TempDir()
	if err := ExtractFile(src, dest, 0); err != nil {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(dest, "a/b/c.txt")) != "c" || readFile(t, filepath.Join(dest, "bin/run.cmd")) != "@echo off" {
		t.Fatal("content mismatch")
	}
}

func TestRejectsUnsafeEntries(t *testing.T) {
	cases := map[string]string{
		"tar dotdot":          tarGz(t, []entry{{name: "../evil", body: "x"}}),
		"tar nested dotdot":   tarGz(t, []entry{{name: "ok/../../evil", body: "x"}}),
		"tar absolute":        tarGz(t, []entry{{name: "/etc/evil", body: "x"}}),
		"tar backslash":       tarGz(t, []entry{{name: `..\evil`, body: "x"}}),
		"tar symlink escape":  tarGz(t, []entry{{name: "l", link: "../../etc"}}),
		"tar symlink abs":     tarGz(t, []entry{{name: "l", link: "/etc/passwd"}}),
		"tar hardlink escape": tarGz(t, []entry{{name: "h", link: "../outside", hard: true}}),
		"tar device":          tarGz(t, []entry{{name: "dev", device: true}}),
		"zip dotdot":          zipFile(t, []entry{{name: "../evil", body: "x"}}),
		"zip absolute":        zipFile(t, []entry{{name: "/evil", body: "x"}}),
		"zip backslash":       zipFile(t, []entry{{name: `a\..\..\evil`, body: "x"}}),
		"zip symlink escape":  zipFile(t, []entry{{name: "l", link: "../../etc"}}),
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			dest := filepath.Join(parent, "work")
			err := ExtractFile(src, dest, 0)
			if !errors.Is(err, ErrUnsafePath) {
				t.Fatalf("err = %v", err)
			}
			if _, err := os.Lstat(filepath.Join(parent, "evil")); err == nil {
				t.Fatal("file written outside destination")
			}
		})
	}
}

func TestZipRejectedBeforeWriting(t *testing.T) {
	src := zipFile(t, []entry{{name: "first.txt", body: "x"}, {name: "../evil", body: "x"}})
	dest := t.TempDir()
	if err := ExtractFile(src, dest, 0); !errors.Is(err, ErrUnsafePath) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "first.txt")); err == nil {
		t.Fatal("zip entries extracted despite unsafe entry")
	}
}

func TestSizeLimitAndFormat(t *testing.T) {
	src := tarGz(t, []entry{{name: "big", body: "0123456789"}})
	if err := ExtractFile(src, t.TempDir(), 5); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v", err)
	}
	p := filepath.Join(t.TempDir(), "x.bin")
	os.WriteFile(p, []byte("not an archive"), 0o644)
	if err := ExtractFile(p, t.TempDir(), 0); !errors.Is(err, ErrUnknownFormat) {
		t.Fatalf("err = %v", err)
	}
}
