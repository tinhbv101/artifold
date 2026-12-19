package pages

import "testing"

func TestPureShell(t *testing.T) {
	canonical := "<!DOCTYPE html>\n<html lang=\"vi\">\n<head>\n<meta charset=\"utf-8\">\n<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n<title>Kế hoạch &amp; việc</title>\n<link rel=\"stylesheet\" href=\"_rt/doc@1.css\">\n<script src=\"_rt/live@1.js\" defer></script>\n<script src=\"_rt/doc@1.js\" defer></script>\n</head>\n<body>\n<div id=\"doc\"></div>\n</body>\n</html>\n"
	for name, html := range map[string]string{
		"canonical": canonical,
		"compact":   `<!DOCTYPE html><link rel="stylesheet" href="_rt/whiteboard@1.css"><div id="board"></div><script src="_rt/whiteboard@1.js" defer></script>`,
		"variants":  `<!doctype html><html lang="en"><head><meta charset=utf-8 /><meta charset="UTF-8"><link rel="stylesheet" href="_rt/doc@1.css" /></head><body><div id="doc"></div><script src="_rt/doc@1.js" defer></script></body></html>`,
	} {
		if !PureShell([]byte(html)) {
			t.Errorf("%s: refused", name)
		}
	}
	for name, html := range map[string]string{
		"inline script":   `<script src="_rt/doc@1.js" defer></script><script>fetch('/x')</script>`,
		"foreign script":  `<script src="evil.js"></script><script src="_rt/doc@1.js" defer></script>`,
		"absolute script": `<script src="https://evil.example.test/_rt/doc@1.js"></script>`,
		"path escape":     `<script src="_rt/../evil.js"></script>`,
		"base":            `<base href="https://evil.example.test/"><script src="_rt/doc@1.js" defer></script>`,
		"handler":         `<div id="doc" onclick="x()"></div><script src="_rt/doc@1.js" defer></script>`,
		"img handler":     `<img src=x onerror="x()"><script src="_rt/doc@1.js" defer></script>`,
		"meta refresh":    `<meta http-equiv="refresh" content="0;url=x"><script src="_rt/doc@1.js" defer></script>`,
		"text":            `<script src="_rt/doc@1.js" defer></script>doc@1.js`,
		"comment":         `<!-- _rt/doc@1.js --><p>trang thường</p>`,
		"uppercase":       `<SCRIPT src="_rt/doc@1.js"></SCRIPT><SCRIPT>x()</SCRIPT>`,
		"title smuggle":   `<title></title><script>x()</script><title></title><script src="_rt/doc@1.js" defer></script>`,
		"empty":           ``,
	} {
		if PureShell([]byte(html)) {
			t.Errorf("%s: accepted", name)
		}
	}
}
