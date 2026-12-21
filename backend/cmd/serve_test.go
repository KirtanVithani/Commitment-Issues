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

func TestValidateListenAddr(t *testing.T) {
	loopbacks := []string{"127.0.0.1:8080", "localhost:8080", "[::1]:8080"}
	for _, addr := range loopbacks {
		if err := validateListenAddr(addr, false); err != nil {
			t.Errorf("validateListenAddr(%q, false) unexpected error: %v", addr, err)
		}
	}

	remotes := []string{"0.0.0.0:8080", "192.168.1.25:8080", "[::]:8080"}
	for _, addr := range remotes {
		if err := validateListenAddr(addr, false); err == nil {
			t.Errorf("validateListenAddr(%q, false) expected error, got nil", addr)
		}
		if err := validateListenAddr(addr, true); err != nil {
			t.Errorf("validateListenAddr(%q, true) unexpected error: %v", addr, err)
		}
	}
}
