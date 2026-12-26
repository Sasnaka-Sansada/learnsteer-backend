package auth

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestComputeXPDeduplicatesRepeatedQuizSubmissions(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:auth_stats_xp_test?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}

	if err := db.Exec(`
		CREATE TABLE submissions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL,
			quiz_id INTEGER NOT NULL,
			score INTEGER NOT NULL,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);
		CREATE TABLE user_lesson_progress (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL,
			lesson_id INTEGER NOT NULL,
			is_completed BOOLEAN DEFAULT 0,
			last_watched_at DATETIME
		);
	`).Error; err != nil {
		t.Fatalf("failed to create test tables: %v", err)
	}

	// User 1 repeats quiz 10 three times (scores: 5, 8, 6 -> best 8)
	// and takes quiz 11 once (score: 4 -> best 4), plus 1 completed lesson (50 XP).
	// Expected XP = (8 + 4) * 10 + 50 = 170 (NOT (5+8+6+4)*10 + 50 = 280).
	if err := db.Exec(`
		INSERT INTO submissions (user_id, quiz_id, score) VALUES
			(1, 10, 5),
			(1, 10, 8),
			(1, 10, 6),
			(1, 11, 4);
		INSERT INTO user_lesson_progress (user_id, lesson_id, is_completed) VALUES
			(1, 1, 1);
	`).Error; err != nil {
		t.Fatalf("failed to seed test rows: %v", err)
	}

	got := computeXP(db, 1)
	if got != 170 {
		t.Fatalf("expected 170 XP using MAX(score) per quiz, got %d", got)
	}
}

func TestComputeIslandRankUnrankedAtZeroXP(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:auth_stats_rank_test?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&User{}); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	if got := computeIslandRank(db, 1, 0); got != 0 {
		t.Fatalf("expected rank 0 for 0 XP user, got %d", got)
	}
	if got := computeIslandRank(db, 1, 100); got != 1 {
		t.Fatalf("expected rank 1 for top positive XP user, got %d", got)
	}
}
