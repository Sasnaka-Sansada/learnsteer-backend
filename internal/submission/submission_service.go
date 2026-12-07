package submission

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/auth"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/quiz"
	"gorm.io/gorm"
)

type Service struct {
	db          *gorm.DB
	quizService *quiz.Service
}

func NewService(db *gorm.DB) *Service {
	return &Service{db: db}
}

// SetQuizService attaches the quiz service so submissions grade and hydrate quiz metadata from the Strapi CMS DB when configured.
func (s *Service) SetQuizService(qs *quiz.Service) {
	s.quizService = qs
}

// evaluateAnswer checks whether a student's selected option is correct for a given question.
// Supports:
//  1. Numeric option DB ID (e.g. "563")
//  2. Option letter (e.g. "a", "A", "b", "c", "d") mapped to q.Options[idx]
//  3. Exact option text match (case-insensitive, trimmed)
//  4. Direct q.CorrectAnswer fallback (for text/short-answer questions without options)
func evaluateAnswer(q quiz.Question, selectedOption string) bool {
	selected := strings.TrimSpace(selectedOption)
	if selected == "" {
		return false
	}

	// 1. Numeric option ID match (frontend DB-ID mode)
	if optID, err := strconv.ParseUint(selected, 10, 64); err == nil {
		for _, opt := range q.Options {
			if opt.ID == uint(optID) {
				return opt.IsCorrect
			}
		}
	}

	selectedLower := strings.ToLower(selected)

	// 2. Single-letter MCQ index match ("a" -> 0, "b" -> 1, ...)
	if len(selectedLower) == 1 && selectedLower[0] >= 'a' && selectedLower[0] <= 'z' && len(q.Options) > 0 {
		idx := int(selectedLower[0] - 'a')
		if idx >= 0 && idx < len(q.Options) {
			return q.Options[idx].IsCorrect
		}
		return false
	}

	// 3. Option text match (case-insensitive)
	for _, opt := range q.Options {
		if strings.ToLower(strings.TrimSpace(opt.Text)) == selectedLower {
			return opt.IsCorrect
		}
	}

	// 4. Fallback to q.CorrectAnswer (e.g. short-answer or legacy letter-only questions)
	correctLower := strings.ToLower(strings.TrimSpace(q.CorrectAnswer))
	return correctLower != "" && selectedLower == correctLower
}

// GradeAndSubmit calculates the score and saves the student's submission
func (s *Service) GradeAndSubmit(userID uint, req SubmitQuizPayload) (*Submission, error) {
	var targetQuiz quiz.Quiz

	// 1. Fetch the quiz with all questions and options (from Strapi CMS DB when configured, else Common Student DB)
	if s.quizService != nil {
		q, err := s.quizService.GetStartQuiz(req.QuizID)
		if err != nil {
			return nil, errors.New("quiz not found")
		}
		targetQuiz = *q
	} else {
		if err := s.db.Preload("Questions.Options").First(&targetQuiz, req.QuizID).Error; err != nil {
			return nil, errors.New("quiz not found")
		}
	}

	// 2. Build a memory map for instant O(1) Question lookups and compute total_marks
	questionsMap := make(map[uint]quiz.Question)
	totalMarks := 0
	for _, q := range targetQuiz.Questions {
		questionsMap[q.ID] = q
		totalMarks += q.Points
	}

	// 3. Grade the student's submission
	var totalScore int
	var submissionAnswers []Answer

	for _, studentAnswer := range req.Answers {
		isCorrect := false

		if q, exists := questionsMap[studentAnswer.QuestionID]; exists {
			if evaluateAnswer(q, studentAnswer.SelectedOption) {
				isCorrect = true
				totalScore += q.Points
			}
		}

		submissionAnswers = append(submissionAnswers, Answer{
			QuestionID:     studentAnswer.QuestionID,
			SelectedOption: studentAnswer.SelectedOption,
			IsCorrect:      isCorrect,
		})
	}

	// 5. Create and save the final Submission record
	now := time.Now()
	startedAt := now
	if req.StartedAt != nil {
		startedAt = *req.StartedAt
	}
	completedAt := now
	if req.CompletedAt != nil {
		completedAt = *req.CompletedAt
	}

	submission := Submission{
		UserID:      userID,
		QuizID:      req.QuizID,
		Score:       totalScore,
		TotalMarks:  totalMarks,
		StartedAt:   startedAt,
		CompletedAt: &completedAt,
		Answers:     submissionAnswers,
	}

	if err := s.db.Create(&submission).Error; err != nil {
		return nil, errors.New("failed to save submission")
	}

	// Update persisted day_streak, island_rank, and xp on the user record
	auth.RecalculateUserStats(s.db, userID)

	return &submission, nil
}

// GetSubmissionsByUser retrieves all submissions for a given user with Quiz metadata,
// student answers, correct answer(s), and per-question Wiwarana from the Strapi CMS DB.
func (s *Service) GetSubmissionsByUser(userID uint) ([]Submission, error) {
	var submissions []Submission
	query := s.db.Where("user_id = ?", userID).Preload("Answers").Order("id desc")
	if s.quizService == nil {
		query = query.Preload("Quiz").Preload("Quiz.Questions.Options")
	}
	if err := query.Find(&submissions).Error; err != nil {
		return nil, err
	}

	for i := range submissions {
		if s.quizService != nil {
			if q, err := s.quizService.GetStartQuiz(submissions[i].QuizID); err == nil && q != nil {
				submissions[i].Quiz = q
			}
		}

		if submissions[i].Quiz == nil {
			continue
		}

		questionsMap := make(map[uint]quiz.Question, len(submissions[i].Quiz.Questions))
		for _, q := range submissions[i].Quiz.Questions {
			questionsMap[q.ID] = q
		}

		for j := range submissions[i].Answers {
			ans := &submissions[i].Answers[j]
			q, ok := questionsMap[ans.QuestionID]
			if !ok {
				continue
			}

			ans.QuestionText = q.TextMarkdown
			ans.Wiwarana = q.Explanation
			ans.WiwaranaImageURL = q.WiwaranaImageURL

			var correctOpts []CorrectOptionDTO
			for _, opt := range q.Options {
				if opt.IsCorrect {
					correctOpts = append(correctOpts, CorrectOptionDTO{
						ID:       opt.ID,
						Text:     opt.Text,
						ImageURL: opt.ImageURL,
					})
				}
			}
			ans.CorrectAnswers = correctOpts
			if len(correctOpts) > 0 {
				ans.CorrectAnswer = correctOpts[0].Text
			} else if q.CorrectAnswer != "" {
				ans.CorrectAnswer = q.CorrectAnswer
			}
		}
	}
	return submissions, nil
}
