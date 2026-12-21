package database

import (
	"bytes"
	"context"
	"database/sql"
	"log"
	"strings"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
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

// resetPoolSettingsForTest clears the read-once pool settings so a test can
// read the environment again, and clears them again when the test ends.
// Test-only.
func resetPoolSettingsForTest(t *testing.T) {
	t.Helper()
	reset := func() {
		poolOnce = sync.Once{}
		mainPoolCfg = PoolConfig{}
		cmsPoolCfg = PoolConfig{}
	}
	reset()
	t.Cleanup(reset)
}

func TestPoolConfigFromEnv(t *testing.T) {
	const openVar, idleVar = "X_MAX_OPEN", "X_MAX_IDLE"
	tests := []struct {
		name     string
		env      map[string]string
		defOpen  int
		defIdle  int
		want     PoolConfig
		wantLog  string // substring expected in the log; "" means no log at all
		wantWarn bool   // the log must be a warning (⚠️), not an info line
	}{
		{"unset uses defaults", nil, 20, 5, PoolConfig{20, 5}, "", false},
		{"blank uses defaults", map[string]string{openVar: "  ", idleVar: ""}, 20, 5, PoolConfig{20, 5}, "", false},
		{"valid values", map[string]string{openVar: "8", idleVar: "3"}, 20, 5, PoolConfig{8, 3}, "", false},
		{"spaces trimmed", map[string]string{openVar: " 8 ", idleVar: " 3"}, 20, 5, PoolConfig{8, 3}, "", false},
		{"idle equal to open ok", map[string]string{openVar: "3", idleVar: "3"}, 10, 2, PoolConfig{3, 3}, "", false},
		{"planned main values", map[string]string{openVar: "8", idleVar: "5"}, 20, 5, PoolConfig{8, 5}, "", false},
		{"planned cms values", map[string]string{openVar: "3", idleVar: "2"}, 10, 2, PoolConfig{3, 2}, "", false},
		{"open not a number", map[string]string{openVar: "eight"}, 20, 5, PoolConfig{20, 5}, "X_MAX_OPEN is not a whole number; using the default 20", true},
		{"open decimal", map[string]string{openVar: "8.5"}, 20, 5, PoolConfig{20, 5}, "X_MAX_OPEN is not a whole number", true},
		{"open too large for int", map[string]string{openVar: "99999999999999999999"}, 20, 5, PoolConfig{20, 5}, "X_MAX_OPEN is not a whole number", true},
		{"open zero", map[string]string{openVar: "0"}, 20, 5, PoolConfig{20, 5}, "X_MAX_OPEN must be above 0; using the default 20", true},
		{"open negative", map[string]string{openVar: "-4"}, 20, 5, PoolConfig{20, 5}, "X_MAX_OPEN must be above 0", true},
		{"open at cap ok", map[string]string{openVar: "40"}, 20, 5, PoolConfig{40, 5}, "", false},
		{"open above cap", map[string]string{openVar: "41"}, 20, 5, PoolConfig{20, 5}, "X_MAX_OPEN is above the maximum of 40; using the default 20", true},
		{"open typo 800", map[string]string{openVar: "800", idleVar: "5"}, 20, 5, PoolConfig{20, 5}, "X_MAX_OPEN is above the maximum of 40", true},
		{"idle above cap", map[string]string{openVar: "8", idleVar: "50"}, 20, 5, PoolConfig{8, 5}, "X_MAX_IDLE is above the maximum of 40", true},
		{"idle not a number", map[string]string{openVar: "8", idleVar: "abc"}, 20, 5, PoolConfig{8, 5}, "X_MAX_IDLE is not a whole number", true},
		{"idle zero", map[string]string{openVar: "8", idleVar: "0"}, 20, 5, PoolConfig{8, 5}, "X_MAX_IDLE must be above 0", true},
		{"idle set larger than open falls back to default idle", map[string]string{openVar: "8", idleVar: "9"}, 20, 5, PoolConfig{8, 5}, "X_MAX_IDLE (9) is larger than X_MAX_OPEN (8); using 5 idle connections instead", true},
		{"idle set larger than open, default idle also too big, capped at open", map[string]string{openVar: "3", idleVar: "9"}, 20, 5, PoolConfig{3, 3}, "using 3 idle connections instead", true},
		{"only open set below default idle lowers idle with an info line", map[string]string{openVar: "2"}, 20, 5, PoolConfig{2, 2}, "ℹ️ X_MAX_OPEN is 2, below the default idle size 5; using 2 idle connections to match", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			buf := captureLog(t)
			got := poolConfigFromEnv(fakeEnv(tc.env), openVar, idleVar, tc.defOpen, tc.defIdle)
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			out := buf.String()
			if tc.wantLog == "" {
				if out != "" {
					t.Fatalf("expected no log output, got %q", out)
				}
				return
			}
			if !strings.Contains(out, tc.wantLog) {
				t.Fatalf("expected log containing %q, got %q", tc.wantLog, out)
			}
			if tc.wantWarn != strings.Contains(out, "⚠️") {
				t.Fatalf("warning marker mismatch (want warning=%v): %q", tc.wantWarn, out)
			}
			if n := strings.Count(strings.TrimSpace(out), "\n") + 1; n != 1 {
				t.Fatalf("expected one log line, got %d: %q", n, out)
			}
		})
	}
}

func TestBadValuesAreNeverLogged(t *testing.T) {
	bad := []string{
		"postgres://user:s3cr3t@db.example.internal:5432/app",
		"s3cr3t-token-value",
		"-123456",
		"987654",
		"12.75",
	}
	for _, raw := range bad {
		buf := captureLog(t)
		poolConfigFromEnv(fakeEnv(map[string]string{"X_MAX_OPEN": raw, "X_MAX_IDLE": raw}), "X_MAX_OPEN", "X_MAX_IDLE", 20, 5)
		out := buf.String()
		if out == "" {
			t.Fatalf("expected warnings for %q", raw)
		}
		for _, leak := range []string{raw, "s3cr3t", "postgres://", "example.internal", "123456", "987654", "12.75"} {
			if strings.Contains(out, leak) {
				t.Fatalf("log contains part of the bad value (%q): %q", leak, out)
			}
		}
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
	resetPoolSettingsForTest(t)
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

// openTestPool opens an in-memory SQLite pool through gorm, the same way the
// production code gets its *sql.DB (gorm.Open then DB()).
func openTestPool(t *testing.T) *sql.DB {
	t.Helper()
	g, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := g.DB()
	if err != nil {
		t.Fatalf("sql.DB: %v", err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	return sqlDB
}

// checkPoolLimits proves the limits are on the real pool: MaxOpenConnections
// from Stats, and the idle limit by opening maxOpen connections, releasing
// them all, and counting how many stay open.
func checkPoolLimits(t *testing.T, sqlDB *sql.DB, wantOpen, wantIdle int) {
	t.Helper()
	if got := sqlDB.Stats().MaxOpenConnections; got != wantOpen {
		t.Fatalf("MaxOpenConnections = %d, want %d", got, wantOpen)
	}
	ctx := context.Background()
	conns := make([]*sql.Conn, 0, wantOpen)
	for i := 0; i < wantOpen; i++ {
		c, err := sqlDB.Conn(ctx)
		if err != nil {
			t.Fatalf("conn %d: %v", i, err)
		}
		conns = append(conns, c)
	}
	if got := sqlDB.Stats().OpenConnections; got != wantOpen {
		t.Fatalf("OpenConnections while all held = %d, want %d", got, wantOpen)
	}
	for _, c := range conns {
		c.Close()
	}
	st := sqlDB.Stats()
	if st.Idle != wantIdle || st.OpenConnections != wantIdle {
		t.Fatalf("after release: idle=%d open=%d, want both %d", st.Idle, st.OpenConnections, wantIdle)
	}
}

func TestSettingsReachTheRealPool(t *testing.T) {
	t.Run("planned values", func(t *testing.T) {
		resetPoolSettingsForTest(t)
		captureLog(t)
		t.Setenv("DB_MAX_OPEN_CONNS", "8")
		t.Setenv("DB_MAX_IDLE_CONNS", "5")
		t.Setenv("CMS_DB_MAX_OPEN_CONNS", "3")
		t.Setenv("CMS_DB_MAX_IDLE_CONNS", "2")
		mainCfg, cmsCfg := poolSettings()

		mainDB := openTestPool(t)
		applyPoolConfig(mainDB, mainCfg)
		checkPoolLimits(t, mainDB, 8, 5)

		cmsDB := openTestPool(t)
		applyPoolConfig(cmsDB, cmsCfg)
		checkPoolLimits(t, cmsDB, 3, 2)
	})
	t.Run("nothing set keeps old limits", func(t *testing.T) {
		resetPoolSettingsForTest(t)
		captureLog(t)
		for _, v := range []string{"DB_MAX_OPEN_CONNS", "DB_MAX_IDLE_CONNS", "CMS_DB_MAX_OPEN_CONNS", "CMS_DB_MAX_IDLE_CONNS"} {
			t.Setenv(v, "")
		}
		mainCfg, cmsCfg := poolSettings()

		mainDB := openTestPool(t)
		applyPoolConfig(mainDB, mainCfg)
		checkPoolLimits(t, mainDB, 20, 5)

		cmsDB := openTestPool(t)
		applyPoolConfig(cmsDB, cmsCfg)
		checkPoolLimits(t, cmsDB, 10, 2)
	})
	t.Run("typo above cap does not reach the pool", func(t *testing.T) {
		resetPoolSettingsForTest(t)
		buf := captureLog(t)
		t.Setenv("DB_MAX_OPEN_CONNS", "800")
		t.Setenv("DB_MAX_IDLE_CONNS", "")
		t.Setenv("CMS_DB_MAX_OPEN_CONNS", "")
		t.Setenv("CMS_DB_MAX_IDLE_CONNS", "")
		mainCfg, _ := poolSettings()

		mainDB := openTestPool(t)
		applyPoolConfig(mainDB, mainCfg)
		checkPoolLimits(t, mainDB, 20, 5)
		if strings.Contains(buf.String(), "800") {
			t.Fatalf("raw value logged: %q", buf.String())
		}
	})
}
