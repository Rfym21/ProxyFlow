package models

import (
	"net/url"
	"testing"
)

func TestFullURLIdentityAndCredentialPresence(t *testing.T) {
	urls := []string{"http://user@host.example:80", "http://user:@host.example:80", (&url.URL{Scheme: "http", Host: "host.example:80", User: url.UserPassword("", "{{PASSWORD_oun0aqsf}}")}).String(), "https://user%3Aname:p%40ss%25@[::1]:443/path%2Fseg?q=a%20b#part", "socks5://[::1]:1080"}
	for _, raw := range urls {
		p, err := ParseProxy(raw)
		if err != nil {
			t.Fatal(raw, err)
		}
		if FormatURL(*p) != raw {
			t.Fatal("full URL lost", FormatURL(*p), raw)
		}
	}
	for _, raw := range []string{"http://", "socks5://host", "http://host:0", "http://host:65536", "http://host:abc", "ftp://host:80", "http://::1:80"} {
		if _, err := ParseProxy(raw); err == nil {
			t.Fatal("invalid URL accepted", raw)
		}
	}
	p, err := ParseProxy("https://host.example")
	if err != nil || p.Host != "host.example:443" || FormatURL(*p) != "https://host.example" {
		t.Fatal("default port lost original URL", p, err)
	}
}
