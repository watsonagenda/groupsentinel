package app

import (
	"testing"
	"time"
)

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

func TestShouldFireDigest(t *testing.T) {
	at := func(h, m int) time.Time {
		return time.Date(2026, 11, 28, h, m, 0, 0, time.UTC)
	}
	if !shouldFireDigest(at(21, 0), 21, 0, "") {
		t.Fatal("21:00 且今天没发过，应当发送")
	}
	if shouldFireDigest(at(21, 0), 21, 0, "2026-11-28") {
		t.Fatal("今天已发过，不应重复")
	}
	if !shouldFireDigest(at(21, 0), 21, 0, "2026-11-27") {
		t.Fatal("跨天（上次是昨天）应允许再发")
	}
	if shouldFireDigest(at(20, 59), 21, 0, "") {
		t.Fatal("差一分钟不应发送")
	}
	if shouldFireDigest(at(21, 1), 21, 0, "") {
		t.Fatal("过点不应补发")
	}
}
