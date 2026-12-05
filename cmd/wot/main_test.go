package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLoopbackHost(t *testing.T) {
	c, err := loadConfig("")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(c.TokenEnv, "")
	handler, err := c.handler("")
	if err != nil {
		t.Fatal(err)
	}
	for host, status := range map[string]int{c.Listen: 200, "unexpected.invalid:8080": 403} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://"+host+"/", nil))
		if rec.Code != status {
			t.Errorf("Host %s: got %d, want %d", host, rec.Code, status)
		}
	}
	c.Listen = "0.0.0.0:8080"
	if _, err := c.handler(""); err == nil {
		t.Fatal("configured a non-loopback listener")
	}
}
