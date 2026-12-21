package config

import "testing"

func TestLoad_AIAllowPrivate(t *testing.T) {
	for v, want := range map[string]bool{"": false, "0": false, "true": false, "1": true} {
		env := validEnv()
		env["TP_AI_ALLOW_PRIVATE"] = v
		c, err := Load(getenv(env))
		if err != nil || c.AIAllowPrivate != want {
			t.Errorf("%q: %v, %v", v, c.AIAllowPrivate, err)
		}
	}
}

func TestLoad_WebhooksAllowPrivate(t *testing.T) {
	for v, want := range map[string]bool{"": false, "0": false, "1": true} {
		env := validEnv()
		env["TP_WEBHOOKS_ALLOW_PRIVATE"] = v
		c, err := Load(getenv(env))
		if err != nil || c.WebhooksAllowPrivate != want {
			t.Errorf("%q: %v, %v", v, c.WebhooksAllowPrivate, err)
		}
	}
}
