package mask

import "testing"

func TestPhone(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"13800138000", "138****8000"},
		{" 13800138000 ", "138****8000"},
		{"123456", "****"},
		{"1234567", "123****4567"},
	}
	for _, tc := range cases {
		if got := Phone(tc.in); got != tc.want {
			t.Fatalf("Phone(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
