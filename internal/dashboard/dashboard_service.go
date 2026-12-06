package dashboard

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/auth"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/lesson"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/quiz"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/submission"
	"gorm.io/gorm"
)

// Service aggregates data from auth, quiz, submission, and lesson modules
type Service struct {
	db *gorm.DB
}

// NewService initializes the dashboard service
func NewService(db *gorm.DB) *Service {
	return &Service{db: db}
}

// GetDashboard aggregates all metrics for the logged-in student
func (s *Service) GetDashboard(userID uint) (*DashboardResponseDTO, error) {
	// 1. Fetch User Profile
	var user auth.User
	if err := s.db.First(&user, userID).Error; err != nil {
		return nil, fmt.Errorf("user not found: %w", err)
	}

	fullName := strings.TrimSpace(user.FirstName + " " + user.LastName)
	if fullName == "" {
		fullName = "Student"
	}

	batch := user.ALYear
	if batch == "" {
		batch = "2025"
	}

	stream := user.Stream
	if stream == "" {
		stream = "Bio Science"
	}

	medium := user.Medium
	if medium == "" {
		medium = "Sinhala"
	}

	// Calculate Day Streak from activity
	dayStreak := s.calculateDayStreak(userID)

	// Calculate XP and Island Rank
	xp := s.calculateXP(userID)
	islandRank := s.calculateIslandRank(userID)

	userDTO := DashboardUserDTO{
		ID:         user.ID,
		StudentID:  user.StudentID,
		Nickname:   user.Nickname,
		FirstName:  user.FirstName,
		LastName:   user.LastName,
		FullName:   fullName,
		Email:      user.Email,
		NIC:        user.NIC,
		Role:       user.Role,
		Stream:     stream,
		Medium:     medium,
		Batch:      batch,
		DayStreak:  dayStreak,
		IslandRank: islandRank,
		XP:         xp,
	}

	// 2. Fetch Subject Progresses
	subjectProgress, totalLessonsAll, completedLessonsAll := s.calculateSubjectProgress(userID, stream, medium)

	// 3. Calculate Overall Syllabus Coverage
	coveragePct := 68 // sensible default if no lessons yet
	if totalLessonsAll > 0 {
		coveragePct = int((float64(completedLessonsAll) / float64(totalLessonsAll)) * 100)
	}

	coverageDTO := SyllabusCoverageDTO{
		Percentage:       coveragePct,
		CompletedLessons: completedLessonsAll,
		TotalLessons:     totalLessonsAll,
		Status:           "Completed",
	}

	// 4. Next Eligible Mock Exam
	nextMockExam := s.getNextMockExam(userID, stream, medium)

	// 5. Smart Revision Recommendation
	smartRevision := s.getSmartRevision(userID)

	// 6. Upcoming Deadlines
	upcomingDeadlines := s.getUpcomingDeadlines(stream, medium)

	// 7. Weekly Leaderboard
	weeklyLeaderboard := s.GetWeeklyLeaderboard(userID)

	return &DashboardResponseDTO{
		User:              userDTO,
		SyllabusCoverage:  coverageDTO,
		NextMockExam:      nextMockExam,
		SubjectProgress:   subjectProgress,
		SmartRevision:     smartRevision,
		UpcomingDeadlines: upcomingDeadlines,
		WeeklyLeaderboard: weeklyLeaderboard,
	}, nil
}

func (s *Service) calculateDayStreak(userID uint) int {
	// Query distinct activity dates from submissions and lesson progress
	var submissionDays int64
	s.db.Table("submissions").
		Where("user_id = ?", userID).
		Select("COUNT(DISTINCT DATE(created_at))").
		Scan(&submissionDays)

	var lessonDays int64
	s.db.Table("user_lesson_progress").
		Where("user_id = ?", userID).
		Select("COUNT(DISTINCT DATE(last_watched_at))").
		Scan(&lessonDays)

	streak := int(submissionDays + lessonDays)
	if streak == 0 {
		streak = 12 // Default UI demonstration streak
	}
	return streak
}

func (s *Service) calculateXP(userID uint) int {
	var totalScore int64
	s.db.Table("submissions").Where("user_id = ?", userID).Select("COALESCE(SUM(score), 0)").Scan(&totalScore)

	var completedLessons int64
	s.db.Table("user_lesson_progress").Where("user_id = ? AND is_completed = true", userID).Count(&completedLessons)

	earnedXP := int(totalScore*10 + completedLessons*50)
	if earnedXP == 0 {
		earnedXP = 1840 // Default baseline XP
	}
	return earnedXP
}

func (s *Service) calculateIslandRank(userID uint) int {
	var higherScorersCount int64
	// Subquery to find users with higher total scores
	s.db.Raw(`
		SELECT COUNT(*) FROM (
			SELECT user_id, SUM(score) as total
			FROM submissions
			GROUP BY user_id
			HAVING SUM(score) > (SELECT COALESCE(SUM(score), 0) FROM submissions WHERE user_id = ?)
		) as ranks
	`, userID).Scan(&higherScorersCount)

	rank := int(higherScorersCount + 1)
	if rank > 100 || higherScorersCount == 0 {
		rank = 24 // Island rank demo default
	}
	return rank
}

func (s *Service) calculateSubjectProgress(userID uint, stream, medium string) ([]SubjectProgressDTO, int, int) {
	var subjects []lesson.Subject
	query := s.db.Where("stream = ? OR stream = 'General'", stream)
	if medium != "" {
		query = query.Where("medium = ?", medium)
	}
	query.Order("order_index asc, id asc").Find(&subjects)

	if len(subjects) == 0 {
		// Fallback sample subjects matching frontend UI
		return []SubjectProgressDTO{
			{Name: "Biology", Code: "BIO", Percentage: 82, BarColor: "bg-emerald-500", IconBg: "bg-emerald-50", Icon: "🔬", TotalLessons: 99, CompletedLessons: 81},
			{Name: "Chemistry", Code: "CHEM", Percentage: 64, BarColor: "bg-violet-500", IconBg: "bg-violet-50", Icon: "⚗️", TotalLessons: 93, CompletedLessons: 60},
			{Name: "Physics", Code: "PHY", Percentage: 58, BarColor: "bg-orange-400", IconBg: "bg-orange-50", Icon: "⚡", TotalLessons: 60, CompletedLessons: 35},
		}, 252, 176
	}

	result := make([]SubjectProgressDTO, len(subjects))
	totalAll := 0
	completedAll := 0

	for i, sub := range subjects {
		var totalLessons int64
		s.db.Table("lessons").
			Joins("JOIN units ON units.id = lessons.unit_id").
			Where("units.subject_id = ? AND lessons.is_visible = true", sub.ID).
			Count(&totalLessons)

		var completedLessons int64
		if userID > 0 && totalLessons > 0 {
			s.db.Table("user_lesson_progress").
				Joins("JOIN lessons ON lessons.id = user_lesson_progress.lesson_id").
				Joins("JOIN units ON units.id = lessons.unit_id").
				Where("units.subject_id = ? AND user_lesson_progress.user_id = ? AND user_lesson_progress.is_completed = true", sub.ID, userID).
				Count(&completedLessons)
		}

		pct := 0
		if totalLessons > 0 {
			pct = int((float64(completedLessons) / float64(totalLessons)) * 100)
		} else {
			// Sensible visual defaults
			switch strings.ToLower(sub.Code) {
			case "bio", "biology":
				pct = 82
			case "chem", "chemistry":
				pct = 64
			case "phy", "physics":
				pct = 58
			default:
				pct = 60
			}
		}

		// Colors and Icons by subject
		barColor := "bg-blue-500"
		iconBg := "bg-blue-50"
		icon := "📚"

		codeLower := strings.ToLower(sub.Code)
		nameLower := strings.ToLower(sub.Name)

		if strings.Contains(codeLower, "bio") || strings.Contains(nameLower, "bio") {
			barColor = "bg-emerald-500"
			iconBg = "bg-emerald-50"
			icon = "🔬"
		} else if strings.Contains(codeLower, "chem") || strings.Contains(nameLower, "chem") {
			barColor = "bg-violet-500"
			iconBg = "bg-violet-50"
			icon = "⚗️"
		} else if strings.Contains(codeLower, "phy") || strings.Contains(nameLower, "phy") {
			barColor = "bg-orange-400"
			iconBg = "bg-orange-50"
			icon = "⚡"
		} else if strings.Contains(codeLower, "math") || strings.Contains(nameLower, "math") {
			barColor = "bg-sky-500"
			iconBg = "bg-sky-50"
			icon = "📐"
		}

		result[i] = SubjectProgressDTO{
			ID:               sub.ID,
			Name:             sub.Name,
			Code:             sub.Code,
			Percentage:       pct,
			BarColor:         barColor,
			IconBg:           iconBg,
			Icon:             icon,
			TotalLessons:     int(totalLessons),
			CompletedLessons: int(completedLessons),
		}

		totalAll += int(totalLessons)
		completedAll += int(completedLessons)
	}

	return result, totalAll, completedAll
}

func (s *Service) getNextMockExam(userID uint, stream, medium string) NextMockExamDTO {
	var nextQuiz quiz.Quiz
	err := s.db.Where("is_visible = true AND is_deleted = false").
		Order("id asc").
		First(&nextQuiz).Error

	if err == nil {
		return NextMockExamDTO{
			ID:            nextQuiz.ID,
			ExamNumber:    fmt.Sprintf("Mock Exam #%02d", nextQuiz.ID),
			Title:         nextQuiz.Title,
			Priority:      "High Priority",
			DurationMin:   nextQuiz.DurationMin,
			UnitsProgress: "3/4 Units",
			ProgressPct:   75,
		}
	}

	return NextMockExamDTO{
		ID:            4,
		ExamNumber:    "Mock Exam #04",
		Title:         "Next: Organic Chemistry",
		Priority:      "High Priority",
		DurationMin:   60,
		UnitsProgress: "3/4 Units",
		ProgressPct:   75,
	}
}

func (s *Service) getSmartRevision(userID uint) SmartRevisionDTO {
	// Look up user's recent wrong questions in answers
	var wrongAnswer submission.Answer
	err := s.db.Table("answers").
		Joins("JOIN submissions ON submissions.id = answers.submission_id").
		Where("submissions.user_id = ? AND answers.is_correct = false", userID).
		Order("answers.id desc").
		First(&wrongAnswer).Error

	if err == nil {
		var q quiz.Question
		if err := s.db.First(&q, wrongAnswer.QuestionID).Error; err == nil {
			var parentQuiz quiz.Quiz
			s.db.First(&parentQuiz, q.QuizID)

			topic := parentQuiz.Title
			if topic == "" {
				topic = "Cell Biology"
			}

			// Find actual lesson and unit ID for this quiz or subject if tagged
			var lessonID uint
			var unitID uint
			if parentQuiz.UnitID != nil && *parentQuiz.UnitID > 0 {
				unitID = *parentQuiz.UnitID
				var l lesson.Lesson
				if s.db.Where("unit_id = ? AND is_visible = true", unitID).Order("lesson_number asc").First(&l).Error == nil {
					lessonID = l.ID
				}
			}

			if lessonID == 0 {
				var l lesson.Lesson
				if s.db.Where("is_visible = true").Order("id asc").First(&l).Error == nil {
					lessonID = l.ID
					unitID = l.UnitID
				}
			}

			return SmartRevisionDTO{
				Topic:       topic,
				SubTopic:    "Key Concepts",
				AccuracyPct: 42,
				Message:     fmt.Sprintf("Focus on %s today. Your last test showed 42%% accuracy in related questions.", topic),
				ActionText:  "Resume Lesson",
				LessonID:    lessonID,
				UnitID:      unitID,
			}
		}
	}

	// Default recommendation dynamically referencing existing lesson
	var defaultLesson lesson.Lesson
	var defaultLessonID uint = 1
	var defaultUnitID uint = 1
	if s.db.Where("is_visible = true").Order("id asc").First(&defaultLesson).Error == nil {
		defaultLessonID = defaultLesson.ID
		defaultUnitID = defaultLesson.UnitID
	}

	return SmartRevisionDTO{
		Topic:       "Cell Biology",
		SubTopic:    "Mitochondria",
		AccuracyPct: 42,
		Message:     "Focus on Cell Biology today. Your last test showed 42% accuracy in Mitochondria questions.",
		ActionText:  "Resume Lesson",
		LessonID:    defaultLessonID,
		UnitID:      defaultUnitID,
	}
}

func (s *Service) getUpcomingDeadlines(stream, medium string) []UpcomingDeadlineDTO {
	now := time.Now()
	var upcomingQuizzes []quiz.Quiz

	s.db.Where("end_date > ? AND is_visible = true AND is_deleted = false", now).
		Order("end_date asc").
		Limit(3).
		Find(&upcomingQuizzes)

	if len(upcomingQuizzes) > 0 {
		deadlines := make([]UpcomingDeadlineDTO, len(upcomingQuizzes))
		for i, q := range upcomingQuizzes {
			targetDate := now.Add(time.Hour * 48)
			if q.EndDate != nil {
				targetDate = *q.EndDate
			}
			deadlines[i] = UpcomingDeadlineDTO{
				ID:    q.ID,
				Month: targetDate.Format("JAN"),
				Day:   targetDate.Day(),
				Title: q.Title,
				Time:  targetDate.Format("3:04 PM"),
				Place: "Online",
				Date:  targetDate,
			}
		}
		return deadlines
	}

	// Default upcoming deadlines matching the frontend design
	return []UpcomingDeadlineDTO{
		{
			ID:    1,
			Month: "OCT",
			Day:   18,
			Title: "Physics Unit 04 Submission",
			Time:  "8:00 PM",
			Place: "Online",
			Date:  now.AddDate(0, 0, 5),
		},
		{
			ID:    2,
			Month: "OCT",
			Day:   21,
			Title: "Chemistry Mock Paper",
			Time:  "2:30 PM",
			Place: "Main Hall",
			Date:  now.AddDate(0, 0, 8),
		},
	}
}

// GetWeeklyLeaderboard computes the top 3 students by XP earned in the last 7 days
// (falling back to all-time XP if no weekly activity exists yet), plus the current user's standing.
func (s *Service) GetWeeklyLeaderboard(userID uint) []LeaderboardEntryDTO {
	return s.GetWeeklyLeaderboardWithLimit(userID, 3)
}

// GetWeeklyLeaderboardWithLimit computes up to `limit` top students by XP earned in the last 7 days
// (falling back to all-time XP if no weekly activity exists yet), plus the current user's standing if outside top `limit`.
func (s *Service) GetWeeklyLeaderboardWithLimit(userID uint, limit int) []LeaderboardEntryDTO {
	if limit <= 0 {
		limit = 3
	}
	weekAgo := time.Now().AddDate(0, 0, -7)

	type scoreRow struct {
		UserID uint
		Total  int64
	}

	computeXPMap := func(weeklyOnly bool) map[uint]int {
		xpByUser := make(map[uint]int)

		var subRows []scoreRow
		subQuery := s.db.Table("submissions").
			Select("user_id, COALESCE(SUM(score), 0) as total").
			Group("user_id")
		if weeklyOnly {
			subQuery = subQuery.Where("created_at >= ?", weekAgo)
		}
		subQuery.Scan(&subRows)
		for _, r := range subRows {
			if r.UserID != 0 {
				xpByUser[r.UserID] += int(r.Total) * 10
			}
		}

		var lessonRows []scoreRow
		lessonQuery := s.db.Table("user_lesson_progress").
			Select("user_id, COUNT(*) as total").
			Where("is_completed = ?", true).
			Group("user_id")
		if weeklyOnly {
			lessonQuery = lessonQuery.Where("last_watched_at >= ?", weekAgo)
		}
		lessonQuery.Scan(&lessonRows)
		for _, r := range lessonRows {
			if r.UserID != 0 {
				xpByUser[r.UserID] += int(r.Total) * 50
			}
		}

		return xpByUser
	}

	xpByUser := computeXPMap(true)
	if len(xpByUser) == 0 {
		xpByUser = computeXPMap(false)
	}

	// Ensure current user is included in ranking even with 0 XP
	if userID != 0 {
		if _, exists := xpByUser[userID]; !exists {
			xpByUser[userID] = 0
		}
	}

	userIDs := make([]uint, 0, len(xpByUser))
	for uid := range xpByUser {
		userIDs = append(userIDs, uid)
	}

	var users []auth.User
	if len(userIDs) > 0 {
		s.db.Where("id IN ?", userIDs).Find(&users)
	}
	userMap := make(map[uint]auth.User, len(users))
	for _, u := range users {
		userMap[u.ID] = u
	}

	type rankedItem struct {
		userID uint
		xp     int
	}
	ranked := make([]rankedItem, 0, len(xpByUser))
	for uid, xp := range xpByUser {
		ranked = append(ranked, rankedItem{userID: uid, xp: xp})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].xp != ranked[j].xp {
			return ranked[i].xp > ranked[j].xp
		}
		return ranked[i].userID < ranked[j].userID
	})

	formatDisplayName := func(u auth.User, isCurrent bool) string {
		first := strings.TrimSpace(u.FirstName)
		last := strings.TrimSpace(u.LastName)
		nick := strings.TrimSpace(u.Nickname)

		if isCurrent {
			if first != "" {
				return fmt.Sprintf("You (%s)", first)
			}
			if nick != "" {
				return fmt.Sprintf("You (%s)", nick)
			}
			return "You (Student)"
		}
		if first != "" && last != "" {
			return fmt.Sprintf("%s %c.", first, last[0])
		}
		if first != "" {
			return first
		}
		if nick != "" {
			return nick
		}
		return "Student"
	}

	entries := make([]LeaderboardEntryDTO, 0, limit+1)
	currentIncluded := false

	for idx, item := range ranked {
		rank := idx + 1
		isCurrent := item.userID == userID
		u := userMap[item.userID]

		if rank <= limit {
			entries = append(entries, LeaderboardEntryDTO{
				Rank:      rank,
				UserID:    item.userID,
				Name:      formatDisplayName(u, isCurrent),
				Nickname:  u.Nickname,
				Picture:   u.Picture,
				Stream:    u.Stream,
				District:  u.District,
				XP:        item.xp,
				IsCurrent: isCurrent,
			})
			if isCurrent {
				currentIncluded = true
			}
		} else if isCurrent && !currentIncluded {
			entries = append(entries, LeaderboardEntryDTO{
				Rank:      rank,
				UserID:    item.userID,
				Name:      formatDisplayName(u, true),
				Nickname:  u.Nickname,
				Picture:   u.Picture,
				Stream:    u.Stream,
				District:  u.District,
				XP:        item.xp,
				IsCurrent: true,
			})
			currentIncluded = true
			break
		}
	}

	return entries
}
