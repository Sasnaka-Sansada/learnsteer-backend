package quiz

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/middleware"
)

const quizPresenceWindow = 15 * time.Minute

// Handler holds the service dependency and in-memory per-quiz presence tracker
type Handler struct {
	service      *Service
	presenceMu   sync.RWMutex
	activeByQuiz map[uint]map[string]time.Time
}

func (h *Handler) markActive(quizID uint, studentKey string) {
	if quizID == 0 || studentKey == "" {
		return
	}
	now := time.Now()
	h.presenceMu.Lock()
	defer h.presenceMu.Unlock()
	if h.activeByQuiz == nil {
		h.activeByQuiz = make(map[uint]map[string]time.Time)
	}
	if h.activeByQuiz[quizID] == nil {
		h.activeByQuiz[quizID] = make(map[string]time.Time)
	}
	h.activeByQuiz[quizID][studentKey] = now
}

func (h *Handler) markInactive(quizID uint, studentKey string) {
	if quizID == 0 || studentKey == "" {
		return
	}
	h.presenceMu.Lock()
	defer h.presenceMu.Unlock()
	if h.activeByQuiz == nil || h.activeByQuiz[quizID] == nil {
		return
	}
	delete(h.activeByQuiz[quizID], studentKey)
	if len(h.activeByQuiz[quizID]) == 0 {
		delete(h.activeByQuiz, quizID)
	}
}

func (h *Handler) activeCount(quizID uint) int {
	if quizID == 0 {
		return 0
	}
	cutoff := time.Now().Add(-quizPresenceWindow)
	h.presenceMu.Lock()
	defer h.presenceMu.Unlock()
	room := h.activeByQuiz[quizID]
	if len(room) == 0 {
		return 0
	}
	count := 0
	for k, seen := range room {
		if seen.Before(cutoff) {
			delete(room, k)
		} else {
			count++
		}
	}
	if len(room) == 0 {
		delete(h.activeByQuiz, quizID)
	}
	return count
}

func presenceKeyFromContext(c *gin.Context) string {
	if sid := strings.TrimSpace(c.GetString("student_id")); sid != "" {
		return sid
	}
	if uid, exists := c.Get("user_id"); exists && uid != nil {
		return strconv.FormatFloat(0, 'f', -1, 64) + ":" + c.ClientIP()
	}
	return c.ClientIP()
}

type VisibilityPayload struct {
	IsVisible *bool `json:"is_visible" binding:"required"`
}

type OptionPayload struct {
	Text string `json:"text" binding:"required"`
	ImageURL string `json:"image_url"`
}

type QuestionPayload struct {
	Type          string          `json:"type" binding:"required"`
	Points        int             `json:"points"`
	TextMarkdown  string          `json:"text_markdown" binding:"required"`
	ImageURL      string          `json:"image_url"`
	Options       []OptionPayload `json:"options" binding:"required,min=2"`
	CorrectAnswer string          `json:"correct_answer" binding:"required,len=1"` // "a", "b", "c", etc.
}

// QuizResponseDTO shapes the final JSON sent to the React frontend
type QuizResponseDTO struct {
	ID               uint           `json:"id"`
	CreatedAt        time.Time      `json:"created_at"`
	Title            string         `json:"title"`
	Description      string         `json:"description"`
	Medium           string         `json:"medium"`
	Stream           pq.StringArray `json:"stream"`
	IsVisible        *bool          `json:"is_visible"`
	DurationMin      int            `json:"duration_min"`
	ReleaseDate      *time.Time     `json:"release_date"`
	EndDate          *time.Time     `json:"end_date"`
	MarkingSchemeURL string         `json:"marking_scheme_url"`
	Attempts         int            `json:"attempts"`        // User-specific data injected safely
	ActiveStudents   int            `json:"active_students"` // Live students currently in exam room (last 15 min)
}

type CreateQuizRequest struct {
	Title       string            `json:"title" binding:"required"`
	Description string            `json:"description"`
	DurationMin int               `json:"duration_min"`
	Medium      string            `json:"medium" binding:"required"`
	Stream []string `json:"stream" binding:"required,min=1"`
	IsVisible   *bool             `json:"is_visible"`
	Questions   []QuestionPayload `json:"questions" binding:"required,min=1"`
}

// NewHandler initializes the handler
func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

// RegisterRoutes automatically sets up the API endpoints for this module.
// This keeps main.go clean.
func (h *Handler) RegisterRoutes(router *gin.RouterGroup) {
	routes := router.Group("/quizzes")
	routes.Use(middleware.RequireAuth())
	{
		routes.GET("", h.ListQuizzes)
		routes.GET("/:id/start", h.StartQuiz)
		routes.GET("/:id/questions", h.GetQuizQuestions)
		routes.POST("/:id/leave", h.LeaveQuiz)
		routes.GET("/:id/leaderboard", h.GetLeaderboard)
		routes.POST(
			"",
			middleware.FeatureToggle("ENABLE_QUIZ_CREATION"),
			h.CreateQuiz,
		)
		routes.PUT(
			"/:id",
			middleware.FeatureToggle("ENABLE_QUIZ_CREATION"),
			h.UpdateQuiz,
		)
		routes.PATCH("/:id/visibility", h.ToggleVisibility)
		routes.DELETE("/:id", h.DeleteQuiz)
	}
}

// CreateQuiz handles creating a new quiz with markdown questions
func (h *Handler) CreateQuiz(c *gin.Context) {
	var req CreateQuizRequest

	// 1. Bind and validate the JSON payload
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "Invalid request payload format",
		})
		return
	}

	// 2. Map the DTO string values to the GORM struct booleans
	quizModel := mapPayloadToModel(req)

	// 3. Save to the database
	if err := h.service.CreateQuiz(&quizModel); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"error":   "Failed to create quiz in the database",
		})
		return
	}

	// 4. Return the created model (which now includes the generated DB IDs)
	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"message": "Quiz created successfully",
		"data":    quizModel,
	})
}

// ListQuizzes returns a paginated list (Lightweight metadata only)
func (h *Handler) ListQuizzes(c *gin.Context) {
	// 1. Parse Query Params with defaults
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "10"))

	// 1. Extract the user's identity from the context (set by the Auth Middleware)
	userRole := c.GetString("user_role")
	userMedium := c.GetString("user_medium")
	userStream := c.GetString("user_stream")

	var filterMedium string
	var filterStream string
	var onlyVisible bool

	// 2. Apply Role-Based Filtering Logic
	switch userRole {
	case "student":
		// Force the filter to match the student's database medium
		filterMedium = userMedium
		filterStream = userStream
		onlyVisible = true // Students NEVER see hidden quizzes
	case "ss_member", "admin":
		// ss_members can see ALL mediums (or filter via query param)
		filterMedium = c.Query("medium")
		filterStream = c.Query("stream")

		// ss_members see everything (visible and hidden) by default,
		// unless they explicitly pass ?visible_only=true in the URL
		onlyVisible = c.Query("visible_only") == "true"
	default:
		// Fallback security: If the token has a weird/missing role, lock it down
		filterMedium = userMedium
		filterStream = userStream
		onlyVisible = true
	}

	// 2. Call Service with the new filter
	quizzes, total, err := h.service.ListQuizzes(page, limit, filterMedium, filterStream, onlyVisible)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch quizzes"})
		return
	}

	// 2. CHECK FOR EMPTY RESULTS
	if len(quizzes) == 0 {
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"error":   "Take a breather! 🧘‍♂️ There are no mock exams live for your medium right now. Relax, review your notes, and check back soon!",
			// You can optionally return the meta so the frontend knows what was searched
			"meta": gin.H{
				"medium": filterMedium,
			},
		})
		return
	}

	// 3. Inject User Attempts if user ID is available
	var userID uint
	if uid, exists := c.Get("userID"); exists {
		switch v := uid.(type) {
		case float64:
			userID = uint(v)
		case uint:
			userID = v
		}
	}
	if userID == 0 {
		if uid, exists := c.Get("user_id"); exists {
			switch v := uid.(type) {
			case float64:
				userID = uint(v)
			case uint:
				userID = v
			}
		}
	}

	quizIDs := make([]uint, len(quizzes))
	for i, q := range quizzes {
		quizIDs[i] = q.ID
	}

	var attemptsMap map[uint]int
	if userID > 0 && len(quizIDs) > 0 {
		attemptsMap, _ = h.service.GetUserAttempts(userID, quizIDs)
	}

	quizDTOs := make([]QuizResponseDTO, len(quizzes))
	for i, q := range quizzes {
		attempts := 0
		if attemptsMap != nil {
			attempts = attemptsMap[q.ID]
		}
		quizDTOs[i] = QuizResponseDTO{
			ID:               q.ID,
			CreatedAt:        q.CreatedAt,
			Title:            q.Title,
			Description:      q.Description,
			Medium:           q.Medium,
			Stream:           q.Stream,
			IsVisible:        q.IsVisible,
			DurationMin:      q.DurationMin,
			ReleaseDate:      q.ReleaseDate,
			EndDate:          q.EndDate,
			MarkingSchemeURL: q.MarkingSchemeURL,
			Attempts:         attempts,
			ActiveStudents:   h.activeCount(q.ID),
		}
	}

	// 4. Return Standard Pagination Response
	c.JSON(http.StatusOK, gin.H{
		"data": quizDTOs,
		"meta": gin.H{
			"page":   page,
			"limit":  limit,
			"total":  total,
			"medium": filterMedium,
		},
	})
}

// StartQuiz returns the full context for a student to take the quiz
func (h *Handler) StartQuiz(c *gin.Context) {
	// 1. Parse ID
	idParam := c.Param("id")
	id, err := strconv.Atoi(idParam)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid quiz ID"})
		return
	}

	// 2. Fetch the "Mega Object" (Quiz + Questions + Options)
	quiz, err := h.service.GetStartQuiz(uint(id))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Quiz not found. DB Error: " + err.Error()})
		return
	}

	for i := 0; i < len(quiz.Questions); i++ {
			quiz.Questions[i].CorrectAnswer = "" // Safe memory modification
			
			for j := 0; j < len(quiz.Questions[i].Options); j++ {
				quiz.Questions[i].Options[j].IsCorrect = false // Safe memory modification
			}
		}

	h.markActive(uint(id), presenceKeyFromContext(c))
	c.JSON(http.StatusOK, quiz)
}

// LeaveQuiz removes the caller from the in-memory active count for a quiz room.
func (h *Handler) LeaveQuiz(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid quiz ID"})
		return
	}
	h.markInactive(uint(id), presenceKeyFromContext(c))
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// GetQuizQuestions returns ONLY the questions for a specific quiz (NEW HANDLER)
func (h *Handler) GetQuizQuestions(c *gin.Context) {
	idParam := c.Param("id")
	id, err := strconv.Atoi(idParam)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "Invalid quiz ID",
		})
		return
	}

	// Fetch questions using the service layer
	h.markActive(uint(id), presenceKeyFromContext(c))
	questions, err := h.service.GetQuestionsByQuizID(uint(id))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"error":   "Failed to fetch questions: " + err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"quiz_id": id,
		"data":    questions,
	})
}

// UpdateQuiz handles the full replacement of a quiz's questions
func (h *Handler) UpdateQuiz(c *gin.Context) {
	// 1. Extract the Quiz ID from the URL
	idParam := c.Param("id")
	quizID, err := strconv.Atoi(idParam)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "Invalid quiz ID",
		})
		return
	}

	var req CreateQuizRequest

	// 2. Bind and validate the incoming JSON replacement
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "Invalid request payload format",
		})
		return
	}

	// 3. Map the DTO to the GORM model
	quizModel := mapPayloadToModel(req)

	// IMPORTANT: Attach the ID from the URL so GORM knows exactly which parent record to update
	quizModel.ID = uint(quizID)

	// 4. Run the update service (which should wipe old questions/options and insert these new ones)
	if err := h.service.UpdateQuiz(&quizModel); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"error":   "Failed to update quiz",
		})
		return
	}

	// 5. Return success
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Quiz updated successfully",
		"data":    quizModel,
	})
}

// ToggleVisibility allows admins to quickly hide or publish a quiz
func (h *Handler) ToggleVisibility(c *gin.Context) {
	idParam := c.Param("id")
	id, err := strconv.Atoi(idParam)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid quiz ID"})
		return
	}

	var payload VisibilityPayload
	if err := c.ShouldBindJSON(&payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "is_visible boolean is required"})
		return
	}

	if err := h.service.UpdateVisibility(uint(id), *payload.IsVisible); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update visibility"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Quiz visibility updated successfully",
	})
}

// DeleteQuiz handles the DELETE /quizzes/:id endpoint
func (h *Handler) DeleteQuiz(c *gin.Context) {
	// 1. Extract and validate the ID
	idParam := c.Param("id")
	id, err := strconv.Atoi(idParam)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "Invalid quiz ID",
		})
		return
	}

	// 2. Optional: Check user role here if you want strictly admins to delete
	userRole := c.GetString("user_role")
	if userRole == "student" {
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"error":   "Students are not allowed to delete quizzes",
		})
		return
	}

	// 3. Call the service
	if err := h.service.DeleteQuiz(uint(id)); err != nil {
		if err.Error() == "quiz not found" {
			c.JSON(http.StatusNotFound, gin.H{
				"success": false,
				"error":   err.Error(),
			})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"error":   "Failed to delete quiz",
		})
		return
	}

	// 4. Return success
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Quiz deleted successfully",
	})
}

func mapPayloadToModel(req CreateQuizRequest) Quiz {
	quiz := Quiz{
		Title:       req.Title,
		Description: req.Description,
		Medium:      req.Medium,
		Stream:      pq.StringArray(req.Stream),
		IsVisible:   req.IsVisible,
		DurationMin: req.DurationMin,
	}

	for _, qReq := range req.Questions {
		question := Question{
			Type:          QuestionType(qReq.Type),
			Points:        qReq.Points,
			TextMarkdown:  qReq.TextMarkdown,
			ImageURL:      qReq.ImageURL,
			CorrectAnswer: strings.ToLower(strings.TrimSpace(qReq.CorrectAnswer)), // Save "a", "b", "c"...
		}

		// Convert the letter ("a", "b", "c"...) to lowercase, grab the first character,
		// and subtract 'a' to get the numeric index (0, 1, 2...)
		correctLetter := strings.ToLower(qReq.CorrectAnswer)[0]
		correctIndex := int(correctLetter - 'a')

		for i, optReq := range qReq.Options {
			option := Option{
				Text: optReq.Text,
				ImageURL:  optReq.ImageURL,
				// If the loop index matches our calculated correctIndex, set to true!
				IsCorrect: (i == correctIndex),
			}
			question.Options = append(question.Options, option)
		}

		quiz.Questions = append(quiz.Questions, question)
	}

	return quiz
}

// WakeUp handles GET /api/v1/wakeup
// Used purely to pre-warm the Heroku dyno and Neon database from a cold start.
func (h *Handler) WakeUp(c *gin.Context) {	
	_ = h.service.PingDB()

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"status":  "awake",
		"message": "Azure is warmed up and running",
	})
}

// GetLeaderboard returns the ranked leaderboard for a specific quiz
func (h *Handler) GetLeaderboard(c *gin.Context) {
	idParam := c.Param("id")
	id, err := strconv.Atoi(idParam)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "Invalid quiz ID",
		})
		return
	}

	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	leaderboard, err := h.service.GetLeaderboard(uint(id), limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"error":   "Failed to fetch leaderboard: " + err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"quiz_id": id,
		"data":    leaderboard,
	})
}
