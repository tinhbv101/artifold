package web

import (
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var cssVar = regexp.MustCompile(`--([a-z0-9-]+): ?(#[0-9a-f]{6})\b`)

func cssColors(block string) map[string]string {
	out := map[string]string{}
	for _, m := range cssVar.FindAllStringSubmatch(block, -1) {
		out[m[1]] = m[2]
	}
	return out
}

// cssTheme reads the token block that follows each marker, up to its closing brace; dark inherits what it does not override.
func cssTheme(t *testing.T, file, light, dark string) map[string]map[string]string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	block := func(marker string) map[string]string {
		_, rest, ok := strings.Cut(string(b), marker)
		if !ok {
			t.Fatalf("%s: no %q", file, marker)
		}
		body, _, _ := strings.Cut(rest, "}")
		return cssColors(body)
	}
	l, d := block(light), block(dark)
	for k, v := range l {
		if d[k] == "" {
			d[k] = v
		}
	}
	return map[string]map[string]string{"light": l, "dark": d}
}

func shellTheme(t *testing.T) map[string]map[string]string {
	return cssTheme(t, "tailwind.css", ":root {", "@variant dark-root {")
}

func runtimeTheme(t *testing.T) map[string]map[string]string {
	return cssTheme(t, "../runtimes/tokens.css", ":root,.tp-light{", "(prefers-color-scheme:dark){:root{")
}

func luminance(hex string) float64 {
	var c [3]float64
	for i := range c {
		n, _ := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		v := float64(n) / 255
		if v <= 0.03928 {
			c[i] = v / 12.92
		} else {
			c[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]
}

func contrast(a, b string) float64 {
	x, y := luminance(a), luminance(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

type pair struct {
	fg, bg string
	min    float64
}

func pairs(min float64, fgs, bgs string) []pair {
	var out []pair
	for _, f := range strings.Fields(fgs) {
		for _, b := range strings.Fields(bgs) {
			out = append(out, pair{f, b, min})
		}
	}
	return out
}

func checkPairs(t *testing.T, name string, themes map[string]map[string]string, ps []pair) {
	t.Helper()
	for theme, c := range themes {
		for _, p := range ps {
			if c[p.fg] == "" || c[p.bg] == "" {
				t.Errorf("%s %s: token %q or %q is missing", name, theme, p.fg, p.bg)
				continue
			}
			if got := contrast(c[p.fg], c[p.bg]); got < p.min {
				t.Errorf("%s %s: %s on %s is %.2f:1, want %.1f:1", name, theme, p.fg, p.bg, got, p.min)
			}
		}
	}
}

func TestShellTokensMeetContrast(t *testing.T) {
	ps := pairs(4.5, "ink muted", "paper card sunk clay-soft")
	ps = append(ps, pairs(4.5, "clay danger", "paper card")...)
	ps = append(ps, pairs(4.5, "clay-ink", "paper card sunk clay-soft")...)
	ps = append(ps, pairs(4.5, "on-clay", "clay clay-hover danger")...)
	ps = append(ps, pairs(4.5, "ok-ink", "ok-soft")...)
	ps = append(ps, pairs(4.5, "paper", "ink")...)
	ps = append(ps, pairs(3, "control clay", "paper card sunk")...)
	checkPairs(t, "shell", shellTheme(t), ps)
}

func TestRuntimeTokensMeetContrast(t *testing.T) {
	ps := pairs(4.5, "tp-ink tp-muted", "tp-paper tp-card tp-sunk tp-col tp-hl")
	ps = append(ps, pairs(4.5, "tp-ink", "tp-gray tp-yellow tp-peach tp-pink tp-green tp-blue tp-purple tp-white tp-ok-soft")...)
	ps = append(ps, pairs(4.5, "tp-clay tp-sel tp-danger tp-warn tp-ok", "tp-paper tp-card")...)
	ps = append(ps, pairs(4.5, "tp-ok", "tp-ok-soft")...)
	for _, fill := range []string{"clay", "sel", "danger", "warn"} {
		ps = append(ps, pair{"tp-on-" + fill, "tp-" + fill, 4.5})
	}
	ps = append(ps, pairs(3, "tp-control tp-clay tp-sel", "tp-paper tp-card tp-sunk tp-col")...)
	checkPairs(t, "runtime", runtimeTheme(t), ps)
}

func TestShellAndRuntimesShareOnePalette(t *testing.T) {
	shell, rt := shellTheme(t), runtimeTheme(t)
	for theme := range shell {
		for _, role := range strings.Fields("paper card sunk ink muted line line-strong control clay clay-soft clay-ink on-clay danger ok-soft") {
			if a, b := shell[theme][role], rt[theme]["tp-"+role]; a == "" || a != b {
				t.Errorf("%s %s: shell %q, runtimes %q", theme, role, a, b)
			}
		}
	}
}

func TestLiveRuntimesTakeTheirPaletteFromTheSharedTokens(t *testing.T) {
	for _, name := range strings.Fields("tasks db form dashboard doc sheet design whiteboard attach-viewer") {
		b, err := os.ReadFile("../runtimes/files/" + name + "@1.css")
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range cssVar.FindAllStringSubmatch(string(b), -1) {
			if !strings.HasSuffix(m[1], "-colour") {
				t.Errorf("%s: --%s is set to %s instead of a shared token", name, m[1], m[2])
			}
		}
	}
}

func TestChartSeriesStandOutOnBothCards(t *testing.T) {
	rt := runtimeTheme(t)
	for file, list := range map[string]*regexp.Regexp{"sheet-extras@1.js": regexp.MustCompile(`SERIES = \[([^\]]+)\]`), "dash@1.js": regexp.MustCompile(`colors: \[([^\]]+)\]`)} {
		b, err := os.ReadFile("../runtimes/files/" + file)
		if err != nil {
			t.Fatal(err)
		}
		m := list.FindSubmatch(b)
		if m == nil {
			t.Fatalf("%s: no chart colours", file)
		}
		for _, c := range regexp.MustCompile(`#[0-9a-f]{6}`).FindAllString(string(m[1]), -1) {
			for theme := range rt {
				if got := contrast(c, rt[theme]["tp-card"]); got < 3 {
					t.Errorf("%s %s on the %s card is %.2f:1", file, c, theme, got)
				}
			}
		}
	}
}
