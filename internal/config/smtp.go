package config

import (
	"fmt"
	"net"
	"net/mail"
	"strconv"
)

// SMTP is the relay for email digests; an empty Host turns them off. Pass is never logged or printed.
type SMTP struct {
	Host, Port, User, Pass, From string
}

// String names the relay without its credentials.
func (s SMTP) String() string {
	if s.Host == "" {
		return "smtp off"
	}
	return "smtp " + net.JoinHostPort(s.Host, s.Port)
}

func loadSMTP(getenv func(string) string) (SMTP, error) {
	s := SMTP{Host: getenv("TP_SMTP_HOST"), Port: getenv("TP_SMTP_PORT"), User: getenv("TP_SMTP_USER"),
		Pass: getenv("TP_SMTP_PASS"), From: getenv("TP_SMTP_FROM")}
	if s.Host == "" {
		return SMTP{}, nil
	}
	if s.Port == "" {
		s.Port = "587"
	}
	if n, err := strconv.Atoi(s.Port); err != nil || n < 1 || n > 65535 {
		return SMTP{}, fmt.Errorf("TP_SMTP_PORT must be a port number")
	}
	if _, err := mail.ParseAddress(s.From); err != nil {
		return SMTP{}, fmt.Errorf("TP_SMTP_FROM must be an email address when TP_SMTP_HOST is set")
	}
	return s, nil
}
