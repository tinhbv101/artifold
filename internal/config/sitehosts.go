package config

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

var siteSlug = regexp.MustCompile(`^[a-z0-9-]{3,40}$`)

// parseSiteHosts reads TP_SITE_HOSTS, "host[:port]=slug" pairs separated by commas, into lower-case host -> site slug.
func parseSiteHosts(v string, origins ...string) (map[string]string, error) {
	out := map[string]string{}
	reserved := map[string]bool{}
	for _, o := range origins {
		if u, err := url.Parse(o); err == nil {
			reserved[strings.ToLower(u.Host)] = true
		}
	}
	for pair := range strings.SplitSeq(v, ",") {
		if strings.TrimSpace(pair) == "" {
			continue
		}
		host, slug, ok := strings.Cut(pair, "=")
		host, slug = strings.ToLower(strings.TrimSpace(host)), strings.TrimSpace(slug)
		if !ok || host == "" || strings.ContainsAny(host, "/@?#= ") || !siteSlug.MatchString(slug) {
			return nil, fmt.Errorf("TP_SITE_HOSTS: %q is not host=slug", strings.TrimSpace(pair))
		}
		if _, dup := out[host]; dup || reserved[host] {
			return nil, fmt.Errorf("TP_SITE_HOSTS: host %q is listed twice or is the app or content host", host)
		}
		out[host] = slug
	}
	return out, nil
}
