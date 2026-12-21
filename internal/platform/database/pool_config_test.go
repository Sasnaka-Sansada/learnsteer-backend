package database

import (
	"bytes"
	"log"
	"strings"
	"testing"
)

// fakeEnv returns a getenv function backed by a map.
func fakeEnv(vals map[string]string) func(string) string {
	return func(k string) string { return vals[k] }
}

// captureLog sends the standard logger to a buffer for the test's duration.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})
	return &buf
}

func TestPoolConfigFromEnv(t *testing.T) {
	const openVar, idleVar = "X_MAX_OPEN", "X_MAX_IDLE"
	tests := []struct {
		name     string
		env      map[string]string
		defOpen  int
		defIdle  int
		want     PoolConfig
		wantWarn string // substring expected in the log; "" means no log at all
	}{
		{"unset uses defaults", nil, 20, 5, PoolConfig{20, 5}, ""},
		{"blank uses defaults", map[string]string{openVar: "  ", idleVar: ""}, 20, 5, PoolConfig{20, 5}, ""},
		{"valid values", map[string]string{openVar: "8", idleVar: "3"}, 20, 5, PoolConfig{8, 3}, ""},
		{"spaces trimmed", map[string]string{openVar: " 8 ", idleVar: " 3"}, 20, 5, PoolConfig{8, 3}, ""},
		{"idle equal to open ok", map[string]string{openVar: "3", idleVar: "3"}, 10, 2, PoolConfig{3, 3}, ""},
		{"open not a number", map[string]string{openVar: "eight"}, 20, 5, PoolConfig{20, 5}, "X_MAX_OPEN=\"eight\""},
		{"open zero", map[string]string{openVar: "0"}, 20, 5, PoolConfig{20, 5}, "X_MAX_OPEN=\"0\""},
		{"open negative", map[string]string{openVar: "-4"}, 20, 5, PoolConfig{20, 5}, "X_MAX_OPEN=\"-4\""},
		{"open decimal", map[string]string{openVar: "8.5"}, 20, 5, PoolConfig{20, 5}, "X_MAX_OPEN=\"8.5\""},
		{"idle not a number", map[string]string{openVar: "8", idleVar: "abc"}, 20, 5, PoolConfig{8, 5}, "X_MAX_IDLE=\"abc\""},
		{"idle zero", map[string]string{openVar: "8", idleVar: "0"}, 20, 5, PoolConfig{8, 5}, "X_MAX_IDLE=\"0\""},
		{"idle larger than open falls back to default idle", map[string]string{openVar: "8", idleVar: "9"}, 20, 5, PoolConfig{8, 5}, "larger than"},
		{"idle larger than open, default idle also too big, capped at open", map[string]string{openVar: "3", idleVar: "9"}, 20, 5, PoolConfig{3, 3}, "larger than"},
		{"only open set below default idle caps idle", map[string]string{openVar: "2"}, 20, 5, PoolConfig{2, 2}, "larger than"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			buf := captureLog(t)
			got := poolConfigFromEnv(fakeEnv(tc.env), openVar, idleVar, tc.defOpen, tc.defIdle)
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			out := buf.String()
			if tc.wantWarn == "" {
				if out != "" {
					t.Fatalf("expected no log output, got %q", out)
				}
				return
			}
			if !strings.Contains(out, "⚠️") || !strings.Contains(out, tc.wantWarn) {
				t.Fatalf("expected a warning containing %q, got %q", tc.wantWarn, out)
			}
		})
	}
}

func TestPoolDefaultsMatchPreviousHardCodedValues(t *testing.T) {
	buf := captureLog(t)
	main := poolConfigFromEnv(fakeEnv(nil), "DB_MAX_OPEN_CONNS", "DB_MAX_IDLE_CONNS", defaultMainMaxOpen, defaultMainMaxIdle)
	cms := poolConfigFromEnv(fakeEnv(nil), "CMS_DB_MAX_OPEN_CONNS", "CMS_DB_MAX_IDLE_CONNS", defaultCMSMaxOpen, defaultCMSMaxIdle)
	if main != (PoolConfig{20, 5}) {
		t.Fatalf("main defaults changed: %+v", main)
	}
	if cms != (PoolConfig{10, 2}) {
		t.Fatalf("cms defaults changed: %+v", cms)
	}
	if buf.Len() != 0 {
		t.Fatalf("defaults should not warn, got %q", buf.String())
	}
}

func TestPoolSettingsLogsOneLineFromRealEnv(t *testing.T) {
	t.Setenv("DB_MAX_OPEN_CONNS", "8")
	t.Setenv("DB_MAX_IDLE_CONNS", "4")
	t.Setenv("CMS_DB_MAX_OPEN_CONNS", "3")
	t.Setenv("CMS_DB_MAX_IDLE_CONNS", "2")
	buf := captureLog(t)
	main, cms := poolSettings()
	if main != (PoolConfig{8, 4}) || cms != (PoolConfig{3, 2}) {
		t.Fatalf("got main %+v cms %+v", main, cms)
	}
	// A second call must not read or log again.
	poolSettings()
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected exactly one log line, got %d: %q", len(lines), buf.String())
	}
	want := "DB pool sizes in effect: main max_open=8 max_idle=4; cms max_open=3 max_idle=2"
	if !strings.Contains(lines[0], want) {
		t.Fatalf("log line %q does not contain %q", lines[0], want)
	}
	if strings.Contains(lines[0], "postgres://") || strings.Contains(lines[0], "password") {
		t.Fatalf("log line must not contain connection details: %q", lines[0])
	}
}
