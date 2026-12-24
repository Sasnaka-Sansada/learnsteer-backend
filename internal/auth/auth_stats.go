package auth

import (
	"time"

	"gorm.io/gorm"
)

// RecalculateUserStats computes real day_streak, xp, and island_rank for a student
// from their persisted activity (submissions, user_lesson_progress, user_sessions)
// and updates the users table in the Common Student DB.
func RecalculateUserStats(db *gorm.DB, userID uint) (dayStreak, islandRank, xp int) {
	if db == nil || userID == 0 {
		return 0, 0, 0
	}

	dayStreak = computeDayStreak(db, userID)
	xp = computeXP(db, userID)

	// Persist XP & DayStreak first so island_rank can compare against updated XP
	_ = db.Model(&User{}).Where("id = ?", userID).Updates(map[string]interface{}{
		"day_streak": dayStreak,
		"xp":         xp,
	}).Error

	islandRank = computeIslandRank(db, userID, xp)

	_ = db.Model(&User{}).Where("id = ?", userID).Update("island_rank", islandRank).Error

	return dayStreak, islandRank, xp
}

// computeDayStreak calculates the consecutive-day activity streak ending today (or yesterday)
// across submissions, lesson progress, and login sessions.
func computeDayStreak(db *gorm.DB, userID uint) int {
	activeDates := make(map[string]struct{})

	collectDates := func(query string, args ...interface{}) {
		var rows []string
		if err := db.Raw(query, args...).Scan(&rows).Error; err == nil {
			for _, raw := range rows {
				if len(raw) >= 10 {
					activeDates[raw[:10]] = struct{}{}
				}
			}
		}
	}

	collectDates("SELECT DISTINCT DATE(created_at) FROM submissions WHERE user_id = ?", userID)
	collectDates("SELECT DISTINCT DATE(last_watched_at) FROM user_lesson_progress WHERE user_id = ? AND last_watched_at IS NOT NULL", userID)
	collectDates("SELECT DISTINCT DATE(login_at) FROM user_sessions WHERE user_id = ?", userID)

	if len(activeDates) == 0 {
		return 0
	}

	now := time.Now().In(time.Local)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)

	// Streak is active if the student had activity today or yesterday
	checkDate := today
	if _, ok := activeDates[checkDate.Format("2006-01-02")]; !ok {
		checkDate = today.AddDate(0, 0, -1)
		if _, ok := activeDates[checkDate.Format("2006-01-02")]; !ok {
			return 0
		}
	}

	streak := 0
	for {
		if _, ok := activeDates[checkDate.Format("2006-01-02")]; !ok {
			break
		}
		streak++
		checkDate = checkDate.AddDate(0, 0, -1)
	}
	return streak
}

// computeXP computes total earned XP: 10 XP per best score point per quiz + 50 XP per completed lesson.
// Grouping by quiz_id and taking MAX(score) prevents users from farming XP by repeating the same quiz.
func computeXP(db *gorm.DB, userID uint) int {
	var totalBestScore int64
	_ = db.Raw(`
		SELECT COALESCE(SUM(best_score), 0)
		FROM (
			SELECT MAX(score) AS best_score
			FROM submissions
			WHERE user_id = ?
			GROUP BY quiz_id
		) best_per_quiz
	`, userID).Scan(&totalBestScore).Error

	var completedLessons int64
	_ = db.Table("user_lesson_progress").
		Where("user_id = ? AND is_completed = ?", userID, true).
		Count(&completedLessons).Error

	return int(totalBestScore*10 + completedLessons*50)
}

// computeIslandRank computes the student's 1-based island rank based on XP across all students.
// Users with 0 XP are unranked (returns 0).
func computeIslandRank(db *gorm.DB, userID uint, userXP int) int {
	if userXP <= 0 {
		return 0
	}
	var higherCount int64
	_ = db.Model(&User{}).
		Where("id <> ? AND xp > ?", userID, userXP).
		Count(&higherCount).Error
	return int(higherCount) + 1
}
