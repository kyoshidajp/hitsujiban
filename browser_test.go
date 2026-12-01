package main

import (
	"reflect"
	"testing"
)

func TestBrowserCommand(t *testing.T) {
	cases := []struct {
		goos string
		want []string
	}{
		{"darwin", []string{"open", "http://127.0.0.1:7465/"}},
		{"linux", []string{"xdg-open", "http://127.0.0.1:7465/"}},
		{"windows", []string{"rundll32", "url.dll,FileProtocolHandler", "http://127.0.0.1:7465/"}},
		{"plan9", nil},
	}
	for _, c := range cases {
		if got := browserCommand(c.goos, "http://127.0.0.1:7465/"); !reflect.DeepEqual(got, c.want) {
			t.Errorf("browserCommand(%q) = %v, want %v", c.goos, got, c.want)
		}
	}
}
