package lesson

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"gorm.io/gorm"
)

type cmsSubjectRow struct {
	ID         uint   `gorm:"column:id"`
	Name       string `gorm:"column:name"`
	Code       string `gorm:"column:code"`
	Stream     string `gorm:"column:stream"`
	Medium     string `gorm:"column:medium"`
	Icon       string `gorm:"column:icon"`
	Color      string `gorm:"column:color"`
	OrderIndex int    `gorm:"column:order"`
}

type cmsUnitRow struct {
	ID          uint   `gorm:"column:id"`
	SubjectID   uint   `gorm:"column:subject_id"`
	UnitNumber  int    `gorm:"column:unit_number"`
	Name        string `gorm:"column:name"`
	Description string `gorm:"column:description"`
	Color       string `gorm:"column:color"`
	OrderIndex  int    `gorm:"column:order"`
}

type cmsLessonRow struct {
	ID           uint   `gorm:"column:id"`
	UnitID       uint   `gorm:"column:unit_id"`
	LessonNumber int    `gorm:"column:lesson_number"`
	Title        string `gorm:"column:title"`
	Instructor   string `gorm:"column:instructor"`
	VideoURL     string `gorm:"column:video_url"`
	DurationMin  int    `gorm:"column:duration_min"`
	LessonType   string `gorm:"column:lesson_type"`
	IsLocked     bool   `gorm:"column:is_locked"`
	OrderIndex   int    `gorm:"column:order"`
	BodyHTML     string `gorm:"column:body_html"`
	Summary      string `gorm:"column:summary"`
}

type cmsNoteRow struct {
	ID          uint   `gorm:"column:id"`
	Title       string `gorm:"column:title"`
	SectionType string `gorm:"column:section_type"`
	Content     string `gorm:"column:content"`
	OrderIndex  int    `gorm:"column:order"`
	ImageURL    string `gorm:"column:image_url"`
}

type cmsResourceRow struct {
	ID          uint   `gorm:"column:id"`
	Title       string `gorm:"column:title"`
	Color       string `gorm:"column:color"`
	ExternalURL string `gorm:"column:external_url"`
	FileType    string `gorm:"column:file_type"`
	FileSize    string `gorm:"column:file_size"`
}

func (s *Service) listSubjectsFromCMS(stream, medium string, userID uint) ([]SubjectSummaryDTO, error) {
	var subjects []cmsSubjectRow
	q := s.cmsDB.Table("ls_subjects")
	if stream != "" {
		q = q.Where("stream = ? OR stream = 'General'", stream)
	}
	if medium != "" {
		q = q.Where("medium = ?", medium)
	}
	if err := q.Order(`"order" asc, id asc`).Find(&subjects).Error; err != nil {
		return nil, err
	}

	result := make([]SubjectSummaryDTO, len(subjects))
	for i, sub := range subjects {
		var lessonIDs []uint
		s.cmsDB.Raw(`
			SELECT l.id
			FROM ls_lessons l
			JOIN ls_lessons_unit_lnk lu ON lu.lesson_id = l.id
			JOIN ls_units_subject_lnk us ON us.unit_id = lu.unit_id
			WHERE us.subject_id = ? AND l.published_at IS NOT NULL
		`, sub.ID).Scan(&lessonIDs)

		var totalPapers int64
		s.cmsDB.Raw(`
			SELECT COUNT(*)
			FROM ls_past_papers p
			JOIN ls_past_papers_subject_lnk ps ON ps.past_paper_id = p.id
			WHERE ps.subject_id = ? AND p.published_at IS NOT NULL
		`, sub.ID).Scan(&totalPapers)

		var completedLessons int64
		if userID > 0 && len(lessonIDs) > 0 {
			s.db.Table("user_lesson_progress").
				Where("user_id = ? AND lesson_id IN ? AND is_completed = true", userID, lessonIDs).
				Count(&completedLessons)
		}

		totalLessons := len(lessonIDs)
		completionPct := 0
		if totalLessons > 0 {
			completionPct = int((float64(completedLessons) / float64(totalLessons)) * 100)
		}

		result[i] = SubjectSummaryDTO{
			ID:            sub.ID,
			Name:          sub.Name,
			Code:          sub.Code,
			Stream:        sub.Stream,
			Medium:        sub.Medium,
			Icon:          sub.Icon,
			Color:         sub.Color,
			TotalLessons:  totalLessons,
			TotalPapers:   int(totalPapers),
			CompletionPct: completionPct,
		}
	}

	return result, nil
}

func (s *Service) getSubjectUnitsFromCMS(subjectID uint, userID uint) ([]UnitSummaryDTO, error) {
	var sub cmsSubjectRow
	if err := s.cmsDB.Table("ls_subjects").Where("id = ?", subjectID).First(&sub).Error; err != nil {
		return nil, errors.New("subject not found")
	}

	var units []cmsUnitRow
	if err := s.cmsDB.Raw(`
		SELECT u.id, us.subject_id, u.unit_number, u.name, COALESCE(u.description, '') AS description, COALESCE(u.color, '#059669') AS color, COALESCE(u."order", 0) AS "order"
		FROM ls_units u
		JOIN ls_units_subject_lnk us ON us.unit_id = u.id
		WHERE us.subject_id = ?
		ORDER BY COALESCE(u."order", 0) ASC, u.unit_number ASC, u.id ASC
	`, subjectID).Scan(&units).Error; err != nil {
		return nil, err
	}

	unitIDs := make([]uint, len(units))
	for i, u := range units {
		unitIDs[i] = u.ID
	}

	lessonsByUnit := make(map[uint][]cmsLessonRow)
	allLessonIDs := make([]uint, 0)
	if len(unitIDs) > 0 {
		var lessons []cmsLessonRow
		if err := s.cmsDB.Raw(`
			SELECT l.id, lu.unit_id, COALESCE(l.lesson_number, 0) AS lesson_number, l.title,
			       COALESCE(l.instructor, '') AS instructor, COALESCE(l.video_url, '') AS video_url,
			       COALESCE(l.duration_min, 0) AS duration_min, COALESCE(l.lesson_type, 'Video') AS lesson_type,
			       COALESCE(l.is_locked, false) AS is_locked, COALESCE(l."order", 0) AS "order"
			FROM ls_lessons l
			JOIN ls_lessons_unit_lnk lu ON lu.lesson_id = l.id
			WHERE lu.unit_id IN ? AND l.published_at IS NOT NULL
			ORDER BY COALESCE(l."order", 0) ASC, COALESCE(l.lesson_number, 0) ASC, l.id ASC
		`, unitIDs).Scan(&lessons).Error; err != nil {
			return nil, err
		}
		for _, l := range lessons {
			lessonsByUnit[l.UnitID] = append(lessonsByUnit[l.UnitID], l)
			allLessonIDs = append(allLessonIDs, l.ID)
		}
	}

	progressMap := make(map[uint]UserLessonProgress)
	if userID > 0 && len(allLessonIDs) > 0 {
		var progresses []UserLessonProgress
		s.db.Table("user_lesson_progress").
			Where("user_id = ? AND lesson_id IN ?", userID, allLessonIDs).
			Find(&progresses)
		for _, p := range progresses {
			progressMap[p.LessonID] = p
		}
	}

	result := make([]UnitSummaryDTO, len(units))
	for i, u := range units {
		uLessons := lessonsByUnit[u.ID]
		completedCount := 0
		lessonsDTO := make([]LessonSummaryDTO, len(uLessons))

		for j, l := range uLessons {
			p, hasProgress := progressMap[l.ID]
			isCompleted := hasProgress && p.IsCompleted
			progressPct := 0
			if hasProgress {
				progressPct = p.ProgressPercent
			}
			if isCompleted {
				completedCount++
			}

			statusText := "Start"
			if isCompleted {
				statusText = "Review"
			} else if progressPct > 0 {
				statusText = fmt.Sprintf("%d%% Done", progressPct)
			} else if l.IsLocked {
				statusText = "Locked"
			}

			lessonsDTO[j] = LessonSummaryDTO{
				ID:           l.ID,
				LessonNumber: l.LessonNumber,
				Title:        l.Title,
				DurationMin:  l.DurationMin,
				LessonType:   l.LessonType,
				IsCompleted:  isCompleted,
				ProgressPct:  progressPct,
				StatusText:   statusText,
				IsLocked:     l.IsLocked,
			}
		}

		result[i] = UnitSummaryDTO{
			ID:               u.ID,
			UnitNumber:       u.UnitNumber,
			Name:             u.Name,
			Description:      u.Description,
			Color:            u.Color,
			TotalLessons:     len(uLessons),
			CompletedLessons: completedCount,
			ProgressRatio:    fmt.Sprintf("%d/%d", completedCount, len(uLessons)),
			Lessons:          lessonsDTO,
		}
	}

	return result, nil
}

func (s *Service) getLessonListOverviewFromCMS(subjectID uint, userID uint, stream, medium string) (*LessonListPageDTO, error) {
	var sub cmsSubjectRow
	if subjectID > 0 {
		if err := s.cmsDB.Table("ls_subjects").Where("id = ?", subjectID).First(&sub).Error; err != nil {
			return nil, errors.New("subject not found")
		}
	} else {
		q := s.cmsDB.Table("ls_subjects").Where("stream = ? OR stream = 'General'", stream)
		if medium != "" {
			q = q.Where("medium = ?", medium)
		}
		q.Order(`"order" asc, id asc`).First(&sub)
	}

	subjectTitle := "Biology"
	if sub.Name != "" {
		subjectTitle = sub.Name
	}

	subjectDetails := fmt.Sprintf("Comprehensive lesson list for the G.C.E. A/L %s syllabus. Master each unit through structured video lessons, practical guides, and assessment modules.", subjectTitle)

	units, err := s.getSubjectUnitsFromCMS(sub.ID, userID)
	if err != nil {
		return nil, err
	}

	totalLessonsCount := 0
	completedLessonsCount := 0
	for _, u := range units {
		totalLessonsCount += u.TotalLessons
		completedLessonsCount += u.CompletedLessons
	}
	pct := 0
	if totalLessonsCount > 0 {
		pct = int(float64(completedLessonsCount) / float64(totalLessonsCount) * 100)
	}

	return &LessonListPageDTO{
		SubjectTitle:   subjectTitle,
		SubjectDetails: subjectDetails,
		Units:          units,
		SubjectProgress: LessonListProgressDTO{
			Percentage:       pct,
			TotalLessons:     totalLessonsCount,
			CompletedLessons: completedLessonsCount,
			StudyTime:        "148 hrs",
		},
		IslandRankGoal: IslandRankGoalDTO{
			Title:       "Island Rank Goal",
			Description: "Maintain top district rank by completing weekly syllabus targets and high-yield question packs.",
		},
		UpcomingMock: UpcomingMockWidgetDTO{
			Name:    fmt.Sprintf("%s-Unit 01 Assesment", subjectTitle[:int(math.Min(float64(len(subjectTitle)), 3))]),
			Details: "Starts in 2 days * 15.00PM",
			Extra:   "Master the expaned Unit 01 Lessons to unlock the practice simulation made early",
		},
	}, nil
}

func (s *Service) getLessonDetailFromCMS(lessonID uint, userID uint) (*LessonDetailDTO, error) {
	var l cmsLessonRow
	err := s.cmsDB.Raw(`
		SELECT l.id, COALESCE(lu.unit_id, 0) AS unit_id, COALESCE(l.lesson_number, 0) AS lesson_number,
		       l.title, COALESCE(l.instructor, '') AS instructor, COALESCE(l.video_url, '') AS video_url,
		       COALESCE(l.duration_min, 0) AS duration_min, COALESCE(l.lesson_type, 'Video') AS lesson_type,
		       COALESCE(l.is_locked, false) AS is_locked, COALESCE(l."order", 0) AS "order",
		       COALESCE(l.body_html, '') AS body_html, COALESCE(l.summary, '') AS summary
		FROM ls_lessons l
		LEFT JOIN ls_lessons_unit_lnk lu ON lu.lesson_id = l.id
		WHERE l.id = ? AND l.published_at IS NOT NULL
		LIMIT 1
	`, lessonID).Scan(&l).Error
	if err != nil {
		return nil, err
	}
	if l.ID == 0 {
		return nil, errors.New("lesson not found")
	}

	var unit cmsUnitRow
	if l.UnitID > 0 {
		s.cmsDB.Raw(`
			SELECT u.id, COALESCE(us.subject_id, 0) AS subject_id, COALESCE(u.unit_number, 0) AS unit_number, u.name
			FROM ls_units u
			LEFT JOIN ls_units_subject_lnk us ON us.unit_id = u.id
			WHERE u.id = ?
			LIMIT 1
		`, l.UnitID).Scan(&unit)
	}

	var subject cmsSubjectRow
	if unit.SubjectID > 0 {
		s.cmsDB.Table("ls_subjects").Where("id = ?", unit.SubjectID).First(&subject)
	}

	var noteRows []cmsNoteRow
	s.cmsDB.Raw(`
		SELECT n.id, COALESCE(n.title, '') AS title, COALESCE(n.section_type, 'text') AS section_type,
		       COALESCE(n.content, '') AS content, COALESCE(n."order", 0) AS "order", COALESCE(n.image_url, '') AS image_url
		FROM components_lesson_note_sections n
		JOIN ls_lessons_cmps c ON c.cmp_id = n.id
		WHERE c.entity_id = ? AND c.field = 'notes'
		ORDER BY c."order" ASC, COALESCE(n."order", 0) ASC, n.id ASC
	`, l.ID).Scan(&noteRows)

	var resRows []cmsResourceRow
	s.cmsDB.Raw(`
		SELECT r.id, COALESCE(r.title, '') AS title, COALESCE(r.color, '#0284c7') AS color,
		       COALESCE(r.external_url, '') AS external_url, COALESCE(r.file_type, 'PDF') AS file_type,
		       COALESCE(r.file_size, '') AS file_size
		FROM components_lesson_resources r
		JOIN ls_lessons_cmps c ON c.cmp_id = r.id
		WHERE c.entity_id = ? AND c.field = 'resources'
		ORDER BY c."order" ASC, r.id ASC
	`, l.ID).Scan(&resRows)

	// Student progress from Common Student DB
	isCompleted := false
	progressPct := 0
	if userID > 0 {
		var progress UserLessonProgress
		if err := s.db.Where("user_id = ? AND lesson_id = ?", userID, lessonID).First(&progress).Error; err == nil {
			isCompleted = progress.IsCompleted
			progressPct = progress.ProgressPercent
		}
	}

	unitDisplay := "Unit 01: Cell Biology"
	if unit.Name != "" {
		unitDisplay = fmt.Sprintf("Unit %02d: %s", unit.UnitNumber, unit.Name)
	}
	subjectDisplay := "Biology"
	if subject.Name != "" {
		subjectDisplay = subject.Name
	}
	instructorDisplay := "Dr. S. Perera"
	if l.Instructor != "" {
		instructorDisplay = l.Instructor
	}
	videoURL := "https://www.youtube.com/embed/fJfTDc3WzQ8?si=RiUL7S5QrngP6anM"
	if l.VideoURL != "" {
		videoURL = l.VideoURL
	}

	notes := make([]LessonNoteDetailDTO, 0, len(noteRows)+1)
	if l.BodyHTML != "" && len(noteRows) == 0 {
		notes = append(notes, LessonNoteDetailDTO{
			ID:              l.ID,
			Title:           l.Title,
			ContentMarkdown: l.BodyHTML,
			SectionType:     "text",
			Icon:            "🔬",
		})
	}
	for _, n := range noteRows {
		notes = append(notes, LessonNoteDetailDTO{
			ID:              n.ID,
			Title:           n.Title,
			ContentMarkdown: n.Content,
			SectionType:     n.SectionType,
			Icon:            "🔬",
		})
	}

	resources := make([]LessonResourceDetailDTO, 0, len(resRows))
	for _, r := range resRows {
		resources = append(resources, LessonResourceDetailDTO{
			ID:       r.ID,
			Title:    r.Title,
			FileURL:  r.ExternalURL,
			FileType: r.FileType,
			FileSize: r.FileSize,
			Color:    r.Color,
		})
	}

	// Keep json import used if needed in future expansions
	_ = json.Valid

	return &LessonDetailDTO{
		ID:              l.ID,
		Title:           l.Title,
		UnitName:        unitDisplay,
		SubjectName:     subjectDisplay,
		Instructor:      instructorDisplay,
		VideoURL:        videoURL,
		DurationMin:     l.DurationMin,
		IsCompleted:     isCompleted,
		ProgressPct:     progressPct,
		Notes:           notes,
		Resources:       resources,
	}, nil
}

// SetCMSDB attaches the optional read-only Strapi CMS database connection.
func (s *Service) SetCMSDB(cmsDB *gorm.DB) {
	s.cmsDB = cmsDB
}
