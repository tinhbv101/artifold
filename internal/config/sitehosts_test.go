package config

import (
	"maps"
	"testing"
)

func TestLoad_SiteHosts(t *testing.T) {
	env := validEnv()
	c, err := Load(getenv(env))
	if err != nil || len(c.SiteHosts) != 0 {
		t.Fatalf("default = %v, %v", c.SiteHosts, err)
	}
	env["TP_SITE_HOSTS"] = " Docs.Example.test=so-tay , wiki.example.test:8443=wiki-nhom "
	c, err = Load(getenv(env))
	want := map[string]string{"docs.example.test": "so-tay", "wiki.example.test:8443": "wiki-nhom"}
	if err != nil || !maps.Equal(c.SiteHosts, want) {
		t.Fatalf("set = %v, %v", c.SiteHosts, err)
	}
	for _, bad := range []string{"docs.example.test", "=so-tay", "docs.example.test=Bad_Slug", "a.test=abc,a.test=def",
		"https://docs.example.test=abc", "docs.example.test/x=abc"} {
		env["TP_SITE_HOSTS"] = bad
		if _, err := Load(getenv(env)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	env["TP_SITE_HOSTS"] = "app.example.test=abc"
	env["TP_APP_ORIGIN"] = "https://app.example.test"
	if _, err := Load(getenv(env)); err == nil {
		t.Error("the app host was accepted as a site host")
	}
}
