package quiz

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/lib/pq"
	"github.com/patrickmn/go-cache"
	"gorm.io/gorm"
)

type cmsQuizRow struct {
	ID               uint       `gorm:"column:id"`
	CreatedAt        time.Time  `gorm:"column:created_at"`
	UpdatedAt        time.Time  `gorm:"column:updated_at"`
	Title            string     `gorm:"column:title"`
	Description      string     `gorm:"column:description"`
	Medium           string     `gorm:"column:medium"`
	StreamsJSON      []byte     `gorm:"column:streams"`
	IsMock           bool       `gorm:"column:is_mock"`
	SessionNumber    int        `gorm:"column:session_number"`
	DurationMin      int        `gorm:"column:duration_min"`
	ReleaseDate      *time.Time `gorm:"column:release_date"`
	EndDate          *time.Time `gorm:"column:end_date"`
	MarkingSchemeURL string     `gorm:"column:marking_scheme_url"`
	Wiwarana         string     `gorm:"column:wiwarana"`
	WiwaranaURL      string     `gorm:"column:wiwarana_url"`
	SubjectID        *uint      `gorm:"column:subject_id"`
	UnitID           *uint      `gorm:"column:unit_id"`
	PublishedAt      *time.Time `gorm:"column:published_at"`
}

type cmsQuestionRow struct {
	ID               uint   `gorm:"column:id"`
	Type             string `gorm:"column:type"`
	Text             string `gorm:"column:text"`
	Explanation      string `gorm:"column:explanation"`
	WiwaranaImageURL string `gorm:"column:wiwarana_image_url"`
	UnitName         string `gorm:"column:unit_name"`
	Points           int    `gorm:"column:points"`
	OrderIndex       int    `gorm:"column:order"`
	ImageURL         string `gorm:"column:image_url"`
}

type cmsOptionRow struct {
	ID         uint   `gorm:"column:id"`
	QuestionID uint   `gorm:"column:question_id"`
	Text       string `gorm:"column:text"`
	ImageURL   string `gorm:"column:image_url"`
	IsCorrect  bool   `gorm:"column:is_correct"`
}

// SetCMSDB attaches the optional read-only Strapi CMS database connection.
func (s *Service) SetCMSDB(cmsDB *gorm.DB) {
	s.cmsDB = cmsDB
}

func mapCMSQuizRow(r cmsQuizRow) Quiz {
	var streams []string
	if len(r.StreamsJSON) > 0 {
		_ = json.Unmarshal(r.StreamsJSON, &streams)
	}
	if len(streams) == 0 {
		streams = []string{"General"}
	}
	isVisible := r.PublishedAt != nil
	markingURL := r.MarkingSchemeURL
	if markingURL == "" {
		markingURL = r.WiwaranaURL
	}
	return Quiz{
		ID:               r.ID,
		CreatedAt:        r.CreatedAt,
		UpdatedAt:        r.UpdatedAt,
		Title:            r.Title,
		Description:      r.Description,
		Medium:           r.Medium,
		Stream:           pq.StringArray(streams),
		IsVisible:        &isVisible,
		IsDeleted:        false,
		DurationMin:      r.DurationMin,
		ReleaseDate:      r.ReleaseDate,
		EndDate:          r.EndDate,
		MarkingSchemeURL: markingURL,
		Wiwarana:         r.Wiwarana,
		WiwaranaURL:      r.WiwaranaURL,
		SubjectID:        r.SubjectID,
		UnitID:           r.UnitID,
		IsMock:           r.IsMock,
		SessionNumber:    r.SessionNumber,
	}
}

func (s *Service) getQuestionsByQuizIDFromCMS(quizID uint) ([]Question, error) {
	var qRows []cmsQuestionRow
	if err := s.cmsDB.Raw(`
		SELECT q.id, COALESCE(q.type, 'mcq') AS type, COALESCE(q.text, '') AS text,
		       COALESCE(q.explanation, '') AS explanation, COALESCE(q.wiwarana_image_url, '') AS wiwarana_image_url,
		       COALESCE(q.unit_name, '') AS unit_name, COALESCE(q.points, 1) AS points,
		       COALESCE(q."order", 0) AS "order", COALESCE(q.image_url, '') AS image_url
		FROM components_quiz_questions q
		JOIN ls_quizzes_cmps c ON c.cmp_id = q.id
		WHERE c.entity_id = ? AND c.field = 'questions'
		ORDER BY c."order" ASC, COALESCE(q."order", 0) ASC, q.id ASC
	`, quizID).Scan(&qRows).Error; err != nil {
		return nil, err
	}

	if len(qRows) == 0 {
		return []Question{}, nil
	}

	qIDs := make([]uint, len(qRows))
	for i, qr := range qRows {
		qIDs[i] = qr.ID
	}

	var optRows []cmsOptionRow
	if err := s.cmsDB.Raw(`
		SELECT o.id, c.entity_id AS question_id, COALESCE(o.text, '') AS text,
		       COALESCE(o.image_url, '') AS image_url, COALESCE(o.is_correct, false) AS is_correct
		FROM components_quiz_options o
		JOIN components_quiz_questions_cmps c ON c.cmp_id = o.id
		WHERE c.entity_id IN ? AND c.field = 'options'
		ORDER BY c."order" ASC, o.id ASC
	`, qIDs).Scan(&optRows).Error; err != nil {
		return nil, err
	}

	optsByQuestion := make(map[uint][]Option)
	for _, o := range optRows {
		optsByQuestion[o.QuestionID] = append(optsByQuestion[o.QuestionID], Option{
			ID:         o.ID,
			QuestionID: o.QuestionID,
			Text:       o.Text,
			ImageURL:   o.ImageURL,
			IsCorrect:  o.IsCorrect,
		})
	}

	questions := make([]Question, len(qRows))
	for i, qr := range qRows {
		qType := TypeMCQ
		if qr.Type != "mcq" && qr.Type != "" {
			qType = TypeText
		}
		opts := optsByQuestion[qr.ID]
		correctLetter := ""
		for idx, o := range opts {
			if o.IsCorrect && idx < 26 {
				correctLetter = string(rune('a' + idx))
				break
			}
		}
		questions[i] = Question{
			ID:               qr.ID,
			QuizID:           quizID,
			Type:             qType,
			TextMarkdown:     qr.Text,
			ImageURL:         qr.ImageURL,
			Explanation:      qr.Explanation,
			WiwaranaImageURL: qr.WiwaranaImageURL,
			UnitName:         qr.UnitName,
			OrderIndex:       qr.OrderIndex,
			Points:           qr.Points,
			CorrectAnswer:    correctLetter,
			Options:          opts,
		}
	}

	return questions, nil
}

func (s *Service) getStartQuizFromCMS(id uint) (*Quiz, error) {
	cacheKey := fmt.Sprintf("cms_quiz_start_%d", id)
	if cachedData, found := s.cache.Get(cacheKey); found {
		return cloneQuiz(cachedData.(*Quiz)), nil
	}

	var row cmsQuizRow
	err := s.cmsDB.Raw(`
		SELECT q.id, q.created_at, q.updated_at, q.title, COALESCE(q.description, '') AS description,
		       COALESCE(q.medium, 'Sinhala') AS medium, q.streams, COALESCE(q.is_mock, false) AS is_mock,
		       COALESCE(q.session_number, 1) AS session_number, COALESCE(q.duration_min, 0) AS duration_min,
		       q.release_date, q.end_date, COALESCE(q.marking_scheme_url, '') AS marking_scheme_url,
		       COALESCE(q.wiwarana, '') AS wiwarana, COALESCE(q.wiwarana_url, '') AS wiwarana_url,
		       qs.subject_id, qu.unit_id, q.published_at
		FROM ls_quizzes q
		LEFT JOIN ls_quizzes_subject_lnk qs ON qs.quiz_id = q.id
		LEFT JOIN ls_quizzes_unit_lnk qu ON qu.quiz_id = q.id
		WHERE q.id = ?
		LIMIT 1
	`, id).Scan(&row).Error
	if err != nil {
		return nil, err
	}
	if row.ID == 0 {
		return nil, errors.New("quiz not found")
	}

	quiz := mapCMSQuizRow(row)
	questions, err := s.getQuestionsByQuizIDFromCMS(quiz.ID)
	if err != nil {
		return nil, err
	}
	quiz.Questions = questions

	s.cache.Set(cacheKey, &quiz, cache.DefaultExpiration)
	return cloneQuiz(&quiz), nil
}

func (s *Service) listQuizzesFromCMS(page, limit int, medium string, stream string, onlyVisible bool) ([]Quiz, int64, error) {
	cacheKey := fmt.Sprintf("cms_quizzes_list_p%d_l%d_m%s_s%s_v%t", page, limit, medium, stream, onlyVisible)
	if cachedData, found := s.cache.Get(cacheKey); found {
		response := cachedData.(map[string]interface{})
		return response["quizzes"].([]Quiz), response["total"].(int64), nil
	}

	whereClause := "WHERE 1=1"
	args := make([]interface{}, 0)
	if onlyVisible {
		whereClause += " AND q.published_at IS NOT NULL"
	} else {
		whereClause += " AND q.published_at IS NULL"
	}
	if medium != "" {
		whereClause += " AND q.medium = ?"
		args = append(args, medium)
	}
	if stream != "" {
		whereClause += " AND EXISTS (SELECT 1 FROM jsonb_array_elements_text(COALESCE(q.streams, '[]'::jsonb)) elem WHERE elem = ?)"
		args = append(args, stream)
	}

	var total int64
	if err := s.cmsDB.Raw("SELECT COUNT(*) FROM ls_quizzes q "+whereClause, args...).Scan(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * limit
	queryArgs := append(append([]interface{}{}, args...), limit, offset)
	var rows []cmsQuizRow
	if err := s.cmsDB.Raw(`
		SELECT q.id, q.created_at, q.updated_at, q.title, COALESCE(q.description, '') AS description,
		       COALESCE(q.medium, 'Sinhala') AS medium, q.streams, COALESCE(q.is_mock, false) AS is_mock,
		       COALESCE(q.session_number, 1) AS session_number, COALESCE(q.duration_min, 0) AS duration_min,
		       q.release_date, q.end_date, COALESCE(q.marking_scheme_url, '') AS marking_scheme_url,
		       COALESCE(q.wiwarana, '') AS wiwarana, COALESCE(q.wiwarana_url, '') AS wiwarana_url,
		       qs.subject_id, qu.unit_id, q.published_at
		FROM ls_quizzes q
		LEFT JOIN ls_quizzes_subject_lnk qs ON qs.quiz_id = q.id
		LEFT JOIN ls_quizzes_unit_lnk qu ON qu.quiz_id = q.id
		`+whereClause+`
		ORDER BY q.created_at DESC
		LIMIT ? OFFSET ?
	`, queryArgs...).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}

	quizzes := make([]Quiz, len(rows))
	for i, r := range rows {
		quizzes[i] = mapCMSQuizRow(r)
	}

	s.cache.Set(cacheKey, map[string]interface{}{
		"quizzes": quizzes,
		"total":   total,
	}, 5*time.Minute)

	return quizzes, total, nil
}
