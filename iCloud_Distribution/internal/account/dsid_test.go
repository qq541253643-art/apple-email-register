package account

import "testing"

func TestParseDSID(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{`"v=1:s=1:d=12345678901"`, "12345678901"},
		{"v=1:s=1:d=12345678901", "12345678901"},
		{"", ""},
		{`"v=1:s=1"`, ""},
	}
	for _, tt := range tests {
		if got := parseDSID(tt.in); got != tt.want {
			t.Fatalf("parseDSID(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
