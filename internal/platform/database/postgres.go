package database

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// NewPostgresDB initializes the database connection with cost-saving pooling settings
func NewPostgresDB() (*gorm.DB, error) {
	config := &gorm.Config{
		Logger: logger.Default.LogMode(logger.Info),
	}

	var dsn string
	if dbURL := os.Getenv("DATABASE_URL"); strings.TrimSpace(dbURL) != "" {
		dsn = strings.TrimSpace(dbURL)
	} else if os.Getenv("DB_HOST") != "" {
		sslMode := os.Getenv("DB_SSLMODE")
		if sslMode == "" {
			sslMode = "require"
		}

		dsn = fmt.Sprintf(
			"host=%s user=%s password=%s dbname=%s port=%s sslmode=%s TimeZone=Asia/Colombo",
			os.Getenv("DB_HOST"),
			os.Getenv("DB_USER"),
			os.Getenv("DB_PASSWORD"),
			os.Getenv("DB_NAME"),
			os.Getenv("DB_PORT"),
			sslMode,
		)
	} else {
		log.Println("⚠️ DATABASE_URL and DB_HOST environment variables not set. Falling back to local SQLite database (learnsteer_dev.db)")
		db, err := gorm.Open(sqlite.Open("learnsteer_dev.db"), config)
		if err != nil {
			return nil, fmt.Errorf("failed to connect to local sqlite database: %w", err)
		}
		log.Println("✅ Local SQLite database connection established for dev mode")
		return db, nil
	}

	db, err := gorm.Open(postgres.Open(dsn), config)
	if err != nil {
		log.Printf("⚠️ PostgreSQL connection failed (%v). Falling back to local SQLite (learnsteer_dev.db)", err)
		sqliteDB, sqliteErr := gorm.Open(sqlite.Open("learnsteer_dev.db"), config)
		if sqliteErr != nil {
			return nil, fmt.Errorf("failed to connect to postgres: %v, and sqlite fallback failed: %w", err, sqliteErr)
		}
		log.Println("✅ Local SQLite database connection established for dev mode")
		return sqliteDB, nil
	}

	// Configure Connection Pooling (CRITICAL for Cost/Stability)
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}

	// Pool sizes come from DB_MAX_OPEN_CONNS / DB_MAX_IDLE_CONNS (defaults 20 / 5).
	mainPool, _ := poolSettings()

	// SetMaxIdleConns: specific number of connections to keep ready
	sqlDB.SetMaxIdleConns(mainPool.MaxIdle)

	// SetMaxOpenConns: limit total open connections to prevent crashing the DB
	sqlDB.SetMaxOpenConns(mainPool.MaxOpen)

	// SetConnMaxLifetime: recycle connections every hour to prevent "stale connection" errors
	sqlDB.SetConnMaxLifetime(time.Hour)

	log.Println("✅ PostgreSQL connection established with pooling configured")
	return db, nil
}

// NewCMSReadOnlyDB initializes an optional read-only connection to the Strapi CMS PostgreSQL database.
// Returns (nil, nil) when CMS_DATABASE_URL is not configured.
func NewCMSReadOnlyDB() (*gorm.DB, error) {
	cmsURL := strings.TrimSpace(os.Getenv("CMS_DATABASE_URL"))
	if cmsURL == "" {
		log.Println("ℹ️ CMS_DATABASE_URL not set; Strapi CMS read-only connection disabled")
		return nil, nil
	}

	config := &gorm.Config{
		Logger: logger.Default.LogMode(logger.Warn),
	}

	cmsDB, err := gorm.Open(postgres.Open(cmsURL), config)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Strapi CMS read-only postgres: %w", err)
	}

	sqlDB, err := cmsDB.DB()
	if err != nil {
		return nil, err
	}

	// Pool sizes come from CMS_DB_MAX_OPEN_CONNS / CMS_DB_MAX_IDLE_CONNS (defaults 10 / 2).
	_, cmsPool := poolSettings()
	sqlDB.SetMaxIdleConns(cmsPool.MaxIdle)
	sqlDB.SetMaxOpenConns(cmsPool.MaxOpen)
	sqlDB.SetConnMaxLifetime(time.Hour)

	if err := sqlDB.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping Strapi CMS read-only postgres: %w", err)
	}

	log.Println("✅ Strapi CMS Read-Only PostgreSQL connection established")
	return cmsDB, nil
}

// Default pool sizes. These are the values the backend used before the sizes
// became settings, so leaving the variables unset changes nothing.
const (
	defaultMainMaxOpen = 20
	defaultMainMaxIdle = 5
	defaultCMSMaxOpen  = 10
	defaultCMSMaxIdle  = 2
)

// PoolConfig holds the connection pool sizes for one database.
type PoolConfig struct {
	MaxOpen int
	MaxIdle int
}

var (
	poolOnce    sync.Once
	mainPoolCfg PoolConfig
	cmsPoolCfg  PoolConfig
)

// poolSettings reads both pools' sizes from the environment once, logs any
// warnings once, and logs one line with the sizes in effect.
func poolSettings() (PoolConfig, PoolConfig) {
	poolOnce.Do(func() {
		mainPoolCfg = poolConfigFromEnv(os.Getenv, "DB_MAX_OPEN_CONNS", "DB_MAX_IDLE_CONNS", defaultMainMaxOpen, defaultMainMaxIdle)
		cmsPoolCfg = poolConfigFromEnv(os.Getenv, "CMS_DB_MAX_OPEN_CONNS", "CMS_DB_MAX_IDLE_CONNS", defaultCMSMaxOpen, defaultCMSMaxIdle)
		log.Printf("ℹ️ DB pool sizes in effect: main max_open=%d max_idle=%d; cms max_open=%d max_idle=%d",
			mainPoolCfg.MaxOpen, mainPoolCfg.MaxIdle, cmsPoolCfg.MaxOpen, cmsPoolCfg.MaxIdle)
	})
	return mainPoolCfg, cmsPoolCfg
}

// poolConfigFromEnv reads one pool's sizes. An unset or blank variable uses
// the default. A bad value (not a whole number, zero or negative) uses the
// default and logs a warning. If idle ends up larger than open, idle falls
// back to its default (never more than open) and a warning is logged.
func poolConfigFromEnv(getenv func(string) string, openVar, idleVar string, defOpen, defIdle int) PoolConfig {
	cfg := PoolConfig{
		MaxOpen: positiveIntSetting(getenv, openVar, defOpen),
		MaxIdle: positiveIntSetting(getenv, idleVar, defIdle),
	}
	if cfg.MaxIdle > cfg.MaxOpen {
		fallback := defIdle
		if fallback > cfg.MaxOpen {
			fallback = cfg.MaxOpen
		}
		log.Printf("⚠️ %s (%d) is larger than %s (%d); using %d idle connections instead",
			idleVar, cfg.MaxIdle, openVar, cfg.MaxOpen, fallback)
		cfg.MaxIdle = fallback
	}
	return cfg
}

// positiveIntSetting returns the variable as a whole number above zero, or the
// default (with a warning when the variable was set but not usable).
func positiveIntSetting(getenv func(string) string, name string, def int) int {
	raw := strings.TrimSpace(getenv(name))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		log.Printf("⚠️ %s=%q is not a whole number above zero; using the default %d", name, raw, def)
		return def
	}
	return n
}
