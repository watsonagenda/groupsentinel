package app

import "testing"

func TestParseClock(t *testing.T) {
	cases := []struct {
	raw  string
		h, m int
		ok   bool
	}{
		{"21:00", 21, 0, true},
		{"9:05", 9, 5, true},
		{"0:0", 0, 0, true},
		{"24:00", 0, 0, false},
		{"12:60", 0, 0, false},
		{"abc", 0, 0, false},
		{"1200", 0, 0, false},
		{"", 0, 0, false},
	}
	for _, c := range cases {
		h, m, ok := parseClock(c.raw)
		if ok != c.ok || (ok && (h != c.h || m != c.m)) {
			t.Errorf("parseClock(%q) = %d:%d,%v，期望 %d:%d,%v", c.raw, h, m, ok, c.h, c.m, c.ok)
		}
	}
}
