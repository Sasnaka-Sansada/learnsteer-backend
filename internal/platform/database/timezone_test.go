package database

import (
	"testing"
	"time"
)

func TestWithISTTimeZone(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"postgres url without query", "postgres://u:p@host:5432/db",
			"postgres://u:p@host:5432/db?TimeZone=Asia/Colombo"},
		{"postgres url with query", "postgres://u:p@host:5432/db?sslmode=require",
			"postgres://u:p@host:5432/db?sslmode=require&TimeZone=Asia/Colombo"},
		{"postgresql scheme", "postgresql://u:p@host/db",
			"postgresql://u:p@host/db?TimeZone=Asia/Colombo"},
		{"upper case scheme", "POSTGRES://u:p@host/db",
			"POSTGRES://u:p@host/db?TimeZone=Asia/Colombo"},
		{"key value dsn", "host=h user=u dbname=d sslmode=require",
			"host=h user=u dbname=d sslmode=require TimeZone=Asia/Colombo"},
		{"url already has timezone", "postgres://u:p@host/db?timezone=UTC",
			"postgres://u:p@host/db?timezone=UTC"},
		{"key value already has timezone", "host=h TimeZone=UTC",
			"host=h TimeZone=UTC"},
		{"mixed case TimeZone in url", "postgres://u:p@host/db?sslmode=require&TIMEZONE=Asia/Kolkata",
			"postgres://u:p@host/db?sslmode=require&TIMEZONE=Asia/Kolkata"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := withISTTimeZone(tc.in); got != tc.want {
				t.Errorf("withISTTimeZone(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestISTLocationOffset(t *testing.T) {
	loc := istLocation()
	if loc == nil {
		t.Fatal("istLocation returned nil")
	}
	_, offset := time.Date(2026, 12, 28, 12, 0, 0, 0, loc).Zone()
	if offset != 5*3600+30*60 {
		t.Errorf("offset = %d seconds, want 19800 (+05:30)", offset)
	}
}
