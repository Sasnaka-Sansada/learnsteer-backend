package database

import (
	"fmt"
	"log"
	"os"
	"strings"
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

	// SetMaxIdleConns: specific number of connections to keep ready (free tier usually allows ~20)
	sqlDB.SetMaxIdleConns(5)

	// SetMaxOpenConns: limit total open connections to prevent crashing the DB
	sqlDB.SetMaxOpenConns(20)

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

	sqlDB.SetMaxIdleConns(2)
	sqlDB.SetMaxOpenConns(10)
	sqlDB.SetConnMaxLifetime(time.Hour)

	if err := sqlDB.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping Strapi CMS read-only postgres: %w", err)
	}

	log.Println("✅ Strapi CMS Read-Only PostgreSQL connection established")
	return cmsDB, nil
}