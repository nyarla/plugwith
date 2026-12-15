package ascii

import "testing"

func TestCopy(t *testing.T) {
	cases := []struct {
		size int
		in   string
		want string
	}{
		{8, "Gain", "Gain\x00\x00\x00\x00"},
		{8, "123456789", "1234567\x00"},
		{8, "a\xffb", "ab\x00\x00\x00\x00\x00\x00"},
		{8, "a\x01b", "a\x01b\x00\x00\x00\x00\x00"},
		{1, "abc", "\x00"},
		{0, "abc", ""},
	}
	for _, tc := range cases {
		buf := make([]byte, tc.size)
		Copy(buf, tc.in)
		if got := string(buf); got != tc.want {
			t.Errorf("Copy(size=%d, %q) = %q, want %q", tc.size, tc.in, got, tc.want)
		}
	}
}

func TestCopyPrintable(t *testing.T) {
	cases := []struct {
		size int
		in   string
		want string
	}{
		{8, "Gain", "Gain\x00\x00\x00\x00"},
		{8, "123456789", "1234567\x00"},
		{8, "a\xffb\x01c", "a_b_c\x00\x00\x00"},
		{5, "a\x7fb", "a_b\x00\x00"},
		{1, "abc", "\x00"},
		{0, "abc", ""},
	}
	for _, tc := range cases {
		buf := make([]byte, tc.size)
		CopyPrintable(buf, tc.in)
		if got := string(buf); got != tc.want {
			t.Errorf("CopyPrintable(size=%d, %q) = %q, want %q", tc.size, tc.in, got, tc.want)
		}
	}
}
