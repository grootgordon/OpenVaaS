package main

import "testing"

func TestListenEndpoint(t *testing.T) {
	for addr, want := range map[string]string{
		":8080":          "http://127.0.0.1:8080",
		"0.0.0.0:8080":   "http://127.0.0.1:8080",
		"[::]:8080":      "http://127.0.0.1:8080",
		"[::1]:8080":     "http://[::1]:8080",
		"localhost:8080": "http://localhost:8080",
	} {
		if endpointOf(addr) != want || portOf(addr) != 8080 {
			t.Errorf("listen %s: got %s, port %d", addr, endpointOf(addr), portOf(addr))
		}
	}
}
