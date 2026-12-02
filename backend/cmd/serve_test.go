package cmd

import "testing"

func TestNormalizeListenAddr(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "127.0.0.1:8080"},
		{":8080", "127.0.0.1:8080"},
		{"9090", "127.0.0.1:9090"},
		{"127.0.0.1:8080", "127.0.0.1:8080"},
		{"0.0.0.0:8080", "0.0.0.0:8080"},
		{"[::1]:8080", "[::1]:8080"},
	}
	for _, tc := range cases {
		if got := normalizeListenAddr(tc.in); got != tc.want {
			t.Errorf("normalizeListenAddr(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
