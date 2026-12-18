package config

import (
	"testing"

	"teampages/internal/ratelimit"
)

func TestLoad_TrustedProxies(t *testing.T) {
	env := validEnv()
	c, err := Load(getenv(env))
	if err != nil || len(c.TrustedProxies) != len(ratelimit.DefaultTrustedProxies) {
		t.Fatalf("default = %v, %v", c.TrustedProxies, err)
	}
	env["TP_TRUSTED_PROXIES"] = "10.0.0.0/8, 192.0.2.1"
	if c, err = Load(getenv(env)); err != nil || len(c.TrustedProxies) != 2 || c.TrustedProxies[1].String() != "192.0.2.1/32" {
		t.Fatalf("set = %v, %v", c.TrustedProxies, err)
	}
	env["TP_TRUSTED_PROXIES"] = "not-a-cidr"
	if _, err := Load(getenv(env)); err == nil {
		t.Error("bad TP_TRUSTED_PROXIES accepted")
	}
}
