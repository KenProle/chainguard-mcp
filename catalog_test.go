package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSitemapErrorDescribesResponse checks that a sitemap that doesn't parse
// fails with an error saying what kind of file came back, as on 2026-12-10
// and 2026-12-11, when the snapshot only reported an XML syntax error.
func TestSitemapErrorDescribesResponse(t *testing.T) {
	// An attribute with no value is valid HTML but not XML, so this fails
	// to decode with the same error as the 2026-12-11 snapshot.
	page := "<!DOCTYPE html>\n<html><head><title>Just a moment</title></head><body>" +
		strings.Repeat("x", 200) + "<input disabled></body></html>"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(page))
	}))
	defer srv.Close()

	c := NewCatalog(http.DefaultClient)
	c.SitemapURL = srv.URL
	_, err := c.Images(context.Background())
	if err == nil {
		t.Fatal("got no error for an HTML page")
	}
	msg := err.Error()
	for _, want := range []string{
		"decoding sitemap: XML syntax error",
		`Content-Type "text/html; charset=utf-8"`,
		`sniffed as "text/html; charset=utf-8"`,
		commas(len(page)) + " bytes",
		`starting "<!DOCTYPE html>\n<html>`,
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q lacks %q", msg, want)
		}
	}
	// Only the start of the body is quoted.
	if strings.Contains(msg, "</body>") {
		t.Errorf("error quotes more than the start of the body: %q", msg)
	}
}

func TestDescribeResponse(t *testing.T) {
	t.Run("no content type", func(t *testing.T) {
		got := describeResponse("", []byte(`<?xml version="1.0"?><urlset>`))
		if !strings.Contains(got, "no Content-Type") || !strings.Contains(got, `sniffed as "text/xml; charset=utf-8"`) {
			t.Errorf("got %q", got)
		}
	})
	t.Run("long header and control characters", func(t *testing.T) {
		got := describeResponse(strings.Repeat("a", 500), []byte("\x1b[31mred\r\n"))
		if strings.Contains(got, strings.Repeat("a", maxDescribedTypeBytes+1)) {
			t.Errorf("header not cut short: %q", got)
		}
		if strings.ContainsAny(got, "\x1b\r\n") {
			t.Errorf("control characters not escaped: %q", got)
		}
	})
}
