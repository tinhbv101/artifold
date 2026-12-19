package config

import (
	"fmt"
	"strings"
	"testing"
)

func TestLoad_SMTP(t *testing.T) {
	env := validEnv()
	c, err := Load(getenv(env))
	if err != nil || c.SMTP != (SMTP{}) {
		t.Fatalf("default = %+v, %v", c.SMTP, err)
	}
	env["TP_SMTP_HOST"] = "smtp.example.test"
	env["TP_SMTP_FROM"] = "Artifold <digest@example.test>"
	env["TP_SMTP_USER"] = "bot"
	env["TP_SMTP_PASS"] = "s3cret"
	c, err = Load(getenv(env))
	want := SMTP{Host: "smtp.example.test", Port: "587", User: "bot", Pass: "s3cret", From: "Artifold <digest@example.test>"}
	if err != nil || c.SMTP != want {
		t.Fatalf("set = %+v, %v", c.SMTP, err)
	}
	env["TP_SMTP_PORT"] = "465"
	if c, err = Load(getenv(env)); err != nil || c.SMTP.Port != "465" {
		t.Fatalf("port = %q, %v", c.SMTP.Port, err)
	}
	if s := fmt.Sprintf("%v %+v", c.SMTP, c); strings.Contains(s, "s3cret") {
		t.Error("formatting the config shows the SMTP password")
	}
	bad := map[string]string{
		"TP_SMTP_PORT": "smtp", "TP_SMTP_FROM": "not an address",
	}
	for k, v := range bad {
		e := validEnv()
		e["TP_SMTP_HOST"], e["TP_SMTP_FROM"] = "smtp.example.test", "digest@example.test"
		e[k] = v
		if _, err := Load(getenv(e)); err == nil {
			t.Errorf("%s=%q accepted", k, v)
		}
	}
	for _, port := range []string{"0", "70000", "-1"} {
		e := validEnv()
		e["TP_SMTP_HOST"], e["TP_SMTP_FROM"], e["TP_SMTP_PORT"] = "smtp.example.test", "digest@example.test", port
		if _, err := Load(getenv(e)); err == nil {
			t.Errorf("port %q accepted", port)
		}
	}
	e := validEnv()
	e["TP_SMTP_HOST"] = "smtp.example.test"
	if _, err := Load(getenv(e)); err == nil {
		t.Error("host without from accepted")
	}
}
