package database

import (
	"database/sql"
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

// istLocation returns the Asia/Colombo (+05:30) time.Location, falling back to a fixed offset
// when tzdata is not installed in the container image.
func istLocation() *time.Location {
	loc, err := time.LoadLocation("Asia/Colombo")
	if err != nil {
		return time.FixedZone("Asia/Colombo", 5*3600+30*60)
	}
	return loc
}

// withISTTimeZone ensures a PostgreSQL DSN includes TimeZone=Asia/Colombo (+05:30).
func withISTTimeZone(dsn string) string {
	lower := strings.ToLower(dsn)
	if strings.Contains(lower, "timezone=") {
		return dsn
	}
	if strings.HasPrefix(lower, "postgres://") || strings.HasPrefix(lower, "postgresql://") {
		sep := "?"
		if strings.Contains(dsn, "?") {
			sep = "&"
		}
		return dsn + sep + "TimeZone=Asia/Colombo"
	}
	return dsn + " TimeZone=Asia/Colombo"
}

// NewPostgresDB initializes the database connection with cost-saving pooling settings
func NewPostgresDB() (*gorm.DB, error) {
	istLoc := istLocation()
	config := &gorm.Config{
		Logger:  logger.Default.LogMode(logger.Info),
		NowFunc: func() time.Time { return time.Now().In(istLoc) },
	}

	var dsn string
	if dbURL := os.Getenv("DATABASE_URL"); strings.TrimSpace(dbURL) != "" {
		dsn = withISTTimeZone(strings.TrimSpace(dbURL))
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

	applyPoolConfig(sqlDB, mainPool)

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
	applyPoolConfig(sqlDB, cmsPool)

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

// applyPoolConfig sets one pool's limits on the real connection pool.
func applyPoolConfig(sqlDB *sql.DB, cfg PoolConfig) {
	// SetMaxIdleConns: specific number of connections to keep ready
	sqlDB.SetMaxIdleConns(cfg.MaxIdle)

	// SetMaxOpenConns: limit total open connections to prevent crashing the DB
	sqlDB.SetMaxOpenConns(cfg.MaxOpen)

	// SetConnMaxLifetime: recycle connections every hour to prevent "stale connection" errors
	sqlDB.SetConnMaxLifetime(time.Hour)
}

// poolConfigFromEnv reads one pool's sizes. An unset or blank variable uses
// the default. A bad value (not a whole number, zero or below, or above
// maxPoolSize) uses the default and logs a warning that names the variable but
// never shows the value. If idle ends up larger than open:
//   - idle was set by its variable: idle falls back to its default (never more
//     than open) and a warning is logged;
//   - idle is the default (variable unset or unusable): idle is lowered to
//     match open and one info line says so.
func poolConfigFromEnv(getenv func(string) string, openVar, idleVar string, defOpen, defIdle int) PoolConfig {
	maxOpen, _ := positiveIntSetting(getenv, openVar, defOpen)
	maxIdle, idleFromVar := positiveIntSetting(getenv, idleVar, defIdle)
	cfg := PoolConfig{MaxOpen: maxOpen, MaxIdle: maxIdle}
	if cfg.MaxIdle > cfg.MaxOpen {
		if !idleFromVar {
			log.Printf("ℹ️ %s is %d, below the default idle size %d; using %d idle connections to match",
				openVar, cfg.MaxOpen, cfg.MaxIdle, cfg.MaxOpen)
			cfg.MaxIdle = cfg.MaxOpen
			return cfg
		}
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

// maxPoolSize is the largest accepted pool size. It is a guard against typos
// such as 800 instead of 8, not a tuning limit.
const maxPoolSize = 40

// positiveIntSetting returns the variable as a whole number from 1 to
// maxPoolSize and true, or the default and false. When the variable is set but
// not usable it logs a warning with the variable name and the reason only:
// the value itself is never logged, in case a secret was pasted by mistake.
func positiveIntSetting(getenv func(string) string, name string, def int) (int, bool) {
	raw := strings.TrimSpace(getenv(name))
	if raw == "" {
		return def, false
	}
	n, err := strconv.Atoi(raw)
	switch {
	case err != nil:
		log.Printf("⚠️ %s is not a whole number; using the default %d", name, def)
	case n <= 0:
		log.Printf("⚠️ %s must be above 0; using the default %d", name, def)
	case n > maxPoolSize:
		log.Printf("⚠️ %s is above the maximum of %d; using the default %d", name, maxPoolSize, def)
	default:
		return n, true
	}
	return def, false
}
