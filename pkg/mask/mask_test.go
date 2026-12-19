package mask

import "testing"

func TestIDCardMaskedFromHash(t *testing.T) {
	if got := IDCardMaskedFromHash(nil); got != "" {
		t.Fatalf("nil 哈希应返回空串，实际=%q", got)
	}
	empty := "  "
	if got := IDCardMaskedFromHash(&empty); got != "" {
		t.Fatalf("空哈希应返回空串，实际=%q", got)
	}
	hash := "9f2c0c8d1f4e5a6b7c8d9e0f1a2b3c4d"
	if got := IDCardMaskedFromHash(&hash); got != IDCardRegisteredMask {
		t.Fatalf("有效哈希应返回全掩码，实际=%q", got)
	}
}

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

func TestOpenID(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"  ", ""},
		{"abcd", "****"},
		{"12345678", "****"},
		{"123456789", "1234****6789"},
		{" oUpF8uMuAJO_M2pxb1Q9zNjWeS6o ", "oUpF****eS6o"},
	}
	for _, tc := range cases {
		if got := OpenID(tc.in); got != tc.want {
			t.Fatalf("OpenID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBankAccount(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"1234", "****"},
		{"12345", "****2345"},
		{" 6222021234567890123 ", "****0123"},
	}
	for _, tc := range cases {
		if got := BankAccount(tc.in); got != tc.want {
			t.Fatalf("BankAccount(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"  ", ""},
		{"王", "*"},
		{"张三", "张**"},
		{" 张三丰 ", "张**"},
	}
	for _, tc := range cases {
		if got := Name(tc.in); got != tc.want {
			t.Fatalf("Name(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
