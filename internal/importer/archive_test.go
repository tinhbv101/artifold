package importer

import (
	"archive/zip"
	"bytes"
	"errors"
	"io/fs"
	"strings"
	"testing"
)

type zipEntry struct {
	name string
	data []byte
	mode fs.FileMode
}

func makeZip(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func entry(name, data string) zipEntry { return zipEntry{name: name, data: []byte(data)} }

func TestOpenZipRefusesUnsafeArchives(t *testing.T) {
	lim := DefaultLimits
	lim.Entries = 3
	tests := []struct {
		name    string
		entries []zipEntry
	}{
		{"parent traversal", []zipEntry{entry("a/../../evil.md", "x")}},
		{"backslash traversal", []zipEntry{entry(`..\evil.md`, "x")}},
		{"absolute path", []zipEntry{entry("/etc/passwd.md", "x")}},
		{"drive letter", []zipEntry{entry("C:/evil.md", "x")}},
		{"nul byte", []zipEntry{entry("a\x00.md", "x")}},
		{"symlink", []zipEntry{{name: "link.md", data: []byte("/etc/passwd"), mode: fs.ModeSymlink | 0o777}}},
		{"too many entries", []zipEntry{entry("1.md", "x"), entry("2.md", "x"), entry("3.md", "x"), entry("4.md", "x")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := openZip(makeZip(t, tt.entries...), lim); !errors.Is(err, ErrUnsafe) {
				t.Fatalf("got %v, want ErrUnsafe", err)
			}
		})
	}
}

func TestArchiveReadCapsFilesAndTotal(t *testing.T) {
	lim := DefaultLimits
	lim.Total = 35
	big := strings.Repeat("a", 20)
	a, err := openZip(makeZip(t, entry("a.md", big), entry("b.md", big), entry("dir/", "")), lim)
	if err != nil {
		t.Fatal(err)
	}
	if got := a.names(); len(got) != 2 {
		t.Fatalf("names %v", got)
	}
	if _, err := a.read("a.md", 10); !errors.Is(err, errFileTooLarge) {
		t.Fatalf("per-file cap: %v", err)
	}
	if b, err := a.read("b.md", 100); err != nil || len(b) != 20 {
		t.Fatalf("read b: %d %v", len(b), err)
	}
	if _, err := a.read("a.md", 100); !errors.Is(err, ErrBomb) {
		t.Fatalf("total cap: %v", err)
	}
	if _, err := a.read("missing.md", 100); !errors.Is(err, errMissing) {
		t.Fatalf("missing: %v", err)
	}
}

func TestZipBombIsRefusedWhileStreaming(t *testing.T) {
	lim := DefaultLimits
	lim.Total = 1 << 20
	zeros := make([]byte, 4<<20)
	a, err := openZip(makeZip(t, zipEntry{name: "bomb.md", data: zeros}), lim)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.read("bomb.md", 8<<20); !errors.Is(err, ErrBomb) {
		t.Fatalf("got %v", err)
	}
}
