package main

import (
	"reflect"
	"testing"
)

func TestActivateCommand(t *testing.T) {
	cases := []struct {
		goos, bundleID string
		want           []string
	}{
		{"darwin", "com.mitchellh.ghostty", []string{"open", "-b", "com.mitchellh.ghostty"}},
		{"darwin", "", nil},
		{"linux", "com.mitchellh.ghostty", nil},
	}
	for _, c := range cases {
		if got := activateCommand(c.goos, c.bundleID); !reflect.DeepEqual(got, c.want) {
			t.Errorf("activateCommand(%q, %q) = %v, want %v", c.goos, c.bundleID, got, c.want)
		}
	}
}
