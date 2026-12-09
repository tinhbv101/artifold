package pages

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

var testLimits = Limits{MaxFileBytes: 10 << 20, MaxVersionBytes: 30 << 20, MaxFiles: 200}

// testMarkers mirrors the board's registry entry; pages cannot import live.
var testMarkers = map[string]string{"board": "_rt/whiteboard@1.js"}

func TestValidatePath(t *testing.T) {
	tests := []struct {
		p  string
		ok bool
	}{
		{"index.html", true},
		{"css/main style.css", true},
		{"ảnh 1.png", true},
		{"a/b/c.js", true},
		{"", false},
		{"/abs", false},
		{"../x", false},
		{"a/../../x", false},
		{"a\\b", false},
		{"a/./b", false},
		{"a//b", false},
		{"dir/", false},
		{"bad\x00name", false},
		{"bad\nname", false},
		{"bad\xffutf8", false},
		{strings.Repeat("a", 513), false},
		{strings.Repeat("a", 512), true},
	}
	for _, tt := range tests {
		err := ValidatePath(tt.p)
		if (err == nil) != tt.ok {
			t.Errorf("ValidatePath(%q) = %v, want ok=%v", tt.p, err, tt.ok)
		}
		if err != nil && !errors.Is(err, ErrInvalid) {
			t.Errorf("ValidatePath(%q) err %v is not ErrInvalid", tt.p, err)
		}
	}
}

func files(paths ...string) []File {
	out := make([]File, len(paths))
	for i, p := range paths {
		out[i] = File{Path: p, Data: []byte("x")}
	}
	return out
}

func paths(fs []File) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.Path
	}
	return out
}

func TestNormalizeUpload(t *testing.T) {
	many := make([]string, 201)
	many[0] = "index.html"
	for i := 1; i < len(many); i++ {
		many[i] = fmt.Sprintf("f%d.txt", i)
	}
	big := append(files("index.html"), File{Path: "big.bin", Data: make([]byte, 10<<20+1)})
	total := files("index.html")
	for i := 0; i < 3; i++ {
		total = append(total, File{Path: fmt.Sprintf("p%d.bin", i), Data: make([]byte, 10<<20)})
	}
	tests := []struct {
		name string
		in   []File
		want []string
	}{
		{"strip top folder", files("my-site/index.html", "my-site/a.css"), []string{"index.html", "a.css"}},
		{"strip keeps subfolders", files("my-site/index.html", "my-site/css/a b.css"), []string{"index.html", "css/a b.css"}},
		{"already root", files("index.html", "css/a.css"), []string{"index.html", "css/a.css"}},
		{"two top folders", files("a/index.html", "b/x.css"), nil},
		{"duplicate", files("index.html", "a.css", "a.css"), nil},
		{"duplicate after strip", files("s/index.html", "s/index.html"), nil},
		{"file too big", big, nil},
		{"too many files", files(many...), nil},
		{"total too big", total, nil},
		{"file and folder clash", files("index.html", "a", "a/b.css"), nil},
		{"bad path", files("index.html", "../x"), nil},
		{"empty", nil, nil},
	}
	for _, tt := range tests {
		got, err := NormalizeUpload(tt.in, testLimits)
		if tt.want == nil {
			if !errors.Is(err, ErrInvalid) {
				t.Errorf("%s: err = %v, want ErrInvalid", tt.name, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: unexpected err %v", tt.name, err)
			continue
		}
		if !reflect.DeepEqual(paths(got), tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, paths(got), tt.want)
		}
	}
}

func TestNormalizeUpload_DoesNotMutateInput(t *testing.T) {
	in := files("my-site/index.html")
	if _, err := NormalizeUpload(in, testLimits); err != nil {
		t.Fatal(err)
	}
	if in[0].Path != "my-site/index.html" {
		t.Errorf("input mutated: %q", in[0].Path)
	}
}

func TestUploadRejectsDataFolder(t *testing.T) {
	for _, in := range [][]File{
		files("index.html", "_data/x.json"),
		files("site/index.html", "site/_data/x"),
	} {
		if _, err := NormalizeUpload(in, testLimits); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "_data") {
			t.Errorf("%v: err = %v, want ErrInvalid about _data", paths(in), err)
		}
	}
	if _, err := NormalizeUpload(files("index.html", "sub/_data/x.json"), testLimits); err != nil {
		t.Errorf("nested _data: unexpected err %v", err)
	}
}

func TestUploadRejectsRuntimeFolder(t *testing.T) {
	for _, in := range [][]File{
		files("index.html", "_rt/x.js"),
		files("site/index.html", "site/_rt/x.js"),
	} {
		if _, err := NormalizeUpload(in, testLimits); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "_rt") {
			t.Errorf("%v: err = %v, want ErrInvalid about _rt", paths(in), err)
		}
	}
	if _, err := NormalizeUpload(files("index.html", "sub/_rt/x.js"), testLimits); err != nil {
		t.Errorf("nested _rt: unexpected err %v", err)
	}
}
