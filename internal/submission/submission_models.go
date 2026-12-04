package submission

import (
	"time"

	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/quiz"
)

type Submission struct {
	ID          uint       `gorm:"primaryKey" json:"id"`
	CreatedAt   time.Time  `json:"created_at"`
	UserID      uint       `gorm:"index" json:"user_id"`
	QuizID      uint       `gorm:"index" json:"quiz_id"`
	Quiz        *quiz.Quiz `gorm:"foreignKey:QuizID;constraint:-;" json:"quiz,omitempty"`
	StartedAt   time.Time  `json:"started_at"`
	CompletedAt *time.Time `json:"completed_at"`
	Score       int        `json:"score"`
	TotalMarks  int        `gorm:"-" json:"total_marks,omitempty"`
	Answers     []Answer   `json:"answers,omitempty"`
}

type CorrectOptionDTO struct {
	ID       uint   `json:"id"`
	Text     string `json:"text"`
	ImageURL string `json:"image_url,omitempty"`
}

type Answer struct {
	ID           uint `gorm:"primaryKey" json:"id"`
	SubmissionID uint `gorm:"index" json:"submission_id"`
	QuestionID   uint `json:"question_id"`

	// User's response
	SelectedOption string `json:"selected_option"` // For MCQ: the chosen option letter (e.g. "a", "b") or option ID
	TextResponse   string `json:"text_response"`   // For text questions: the written answer

	IsCorrect bool `json:"is_correct"`

	// Hydrated from Strapi CMS DB on GET /submissions (never stored in Common Student DB)
	QuestionText     string             `gorm:"-" json:"question_text,omitempty"`
	CorrectAnswers   []CorrectOptionDTO `gorm:"-" json:"correct_answers,omitempty"`
	CorrectAnswer    string             `gorm:"-" json:"correct_answer,omitempty"`
	Wiwarana         string             `gorm:"-" json:"wiwarana,omitempty"`
	WiwaranaImageURL string             `gorm:"-" json:"wiwarana_image_url,omitempty"`
}

// SubmissionAnswerDTO is the clean per-question review payload returned by GET /api/v1/submissions
type SubmissionAnswerDTO struct {
	QuestionID       uint               `json:"question_id"`
	QuestionText     string             `json:"question_text,omitempty"`
	SelectedOption   string             `json:"selected_option"`
	IsCorrect        bool               `json:"is_correct"`
	CorrectAnswer    string             `json:"correct_answer,omitempty"`
	CorrectAnswers   []CorrectOptionDTO `json:"correct_answers,omitempty"`
	Wiwarana         string             `json:"wiwarana,omitempty"`
	WiwaranaImageURL string             `json:"wiwarana_image_url,omitempty"`
}

// SubmissionResponseDTO is the clean submission history payload returned by GET /api/v1/submissions
type SubmissionResponseDTO struct {
	ID          uint                  `json:"id"`
	QuizID      uint                  `json:"quiz_id"`
	QuizTitle   string                `json:"quiz_title,omitempty"`
	Wiwarana    string                `json:"wiwarana,omitempty"`
	WiwaranaURL string                `json:"wiwarana_url,omitempty"`
	Score       int                   `json:"score"`
	TotalMarks  int                   `json:"total_marks"`
	StartedAt   time.Time             `json:"started_at"`
	CompletedAt *time.Time            `json:"completed_at,omitempty"`
	Answers     []SubmissionAnswerDTO `json:"answers"`
}

// ToResponseDTO converts a Submission into the clean API response shape.
func (s Submission) ToResponseDTO() SubmissionResponseDTO {
	dto := SubmissionResponseDTO{
		ID:          s.ID,
		QuizID:      s.QuizID,
		Score:       s.Score,
		StartedAt:   s.StartedAt,
		CompletedAt: s.CompletedAt,
		Answers:     make([]SubmissionAnswerDTO, len(s.Answers)),
	}
	if s.Quiz != nil {
		dto.QuizTitle = s.Quiz.Title
		dto.Wiwarana = s.Quiz.Wiwarana
		dto.WiwaranaURL = s.Quiz.WiwaranaURL
		total := 0
		for _, q := range s.Quiz.Questions {
			total += q.Points
		}
		dto.TotalMarks = total
	}
	for i, a := range s.Answers {
		dto.Answers[i] = SubmissionAnswerDTO{
			QuestionID:       a.QuestionID,
			QuestionText:     a.QuestionText,
			SelectedOption:   a.SelectedOption,
			IsCorrect:        a.IsCorrect,
			CorrectAnswer:    a.CorrectAnswer,
			CorrectAnswers:   a.CorrectAnswers,
			Wiwarana:         a.Wiwarana,
			WiwaranaImageURL: a.WiwaranaImageURL,
		}
	}
	return dto
}
