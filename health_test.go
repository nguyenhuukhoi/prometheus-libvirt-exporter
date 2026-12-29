package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthListener(t *testing.T) {
	for _, test := range []struct {
		status int
		body   string
		ok     bool
	}{
		{200, "OK\n", true},
		{200, "OK\nextra", false},
		{401, "", false},
		{302, "", false},
		{503, "", false},
	} {
		t.Run(fmt.Sprint(test.status), func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/-/healthy" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				w.Header().Set("Location", "/metrics")
				w.WriteHeader(test.status)
				fmt.Fprint(w, test.body)
			}))
			defer s.Close()
			addr := s.Listener.Addr().String()
			if err := checkListener(addr, ""); (err == nil) != test.ok {
				t.Fatalf("checkListener error = %v", err)
			}
			if err := checkListener(addr, "tcp"); err != nil {
				t.Fatal(err)
			}
		})
	}
	if checkListener("127.0.0.1:9000", "invalid") == nil {
		t.Fatal("invalid mode accepted")
	}
}
