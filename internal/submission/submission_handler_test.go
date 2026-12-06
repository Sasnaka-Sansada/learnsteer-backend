package submission

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/quiz" // Adjust to your actual module path
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// setupSubmissionTestEnv initializes the DB, seeds a test quiz, and mocks the auth middleware
func setupSubmissionTestEnv() (*gin.Engine, *gorm.DB, uint, uint) {
	// 1. Setup In-Memory DB
	db, _ := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})

	// Migrate all necessary tables, including quiz.Option!
	db.AutoMigrate(&quiz.Quiz{}, &quiz.Question{}, &quiz.Option{}, &Submission{}, &Answer{})

	// 2. Seed Test Data (The new "Truth" in the database)
	testQuiz := quiz.Quiz{Title: "Physics Unit 1"}
	db.Create(&testQuiz)

	q1 := quiz.Question{
		QuizID:        testQuiz.ID,
		Type:          quiz.TypeMCQ,
		Points:        10,
		CorrectAnswer: "b", // The grading service compares selected_option against this
		Options: []quiz.Option{
			{Text: "10 m/s", IsCorrect: false}, // "a"
			{Text: "14 m/s", IsCorrect: true},  // "b" - correct
			{Text: "12 m/s", IsCorrect: false}, // "c"
		},
	}
	db.Create(&q1)

	// 3. Setup Router and Handlers
	service := NewService(db)
	handler := NewHandler(service)

	gin.SetMode(gin.TestMode)
	router := gin.Default()

	// 4. Mock the Auth Middleware
	// We inject a fake userID into the context, perfectly matching your AuthMiddleware
	router.Use(func(c *gin.Context) {
		c.Set("userID", uint(99)) // Mock Student ID
		c.Next()
	})

	router.POST("/create_submission", handler.SubmitQuiz)
	router.GET("/get_submissions", handler.GetMySubmissions)

	return router, db, testQuiz.ID, q1.ID
}

func TestAutoGradingLogic(t *testing.T) {
	router, _, quizID, q1ID := setupSubmissionTestEnv()

	// ---------------------------------------------------------
	// TEST CASE 1: Correct Answer
	// ---------------------------------------------------------
	t.Run("Calculates Points for Correct Answer", func(t *testing.T) {
		// Use the DTO struct that the handler expects
		payload := SubmitQuizPayload{
			QuizID: quizID,
			Answers: []SubmitAnswerPayload{
				{QuestionID: q1ID, SelectedOption: "b"}, // "b" maps to index 1 (IsCorrect: true)
			},
		}

		body, _ := json.Marshal(payload)
		req, _ := http.NewRequest("POST", "/create_submission", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")

		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusCreated {
			t.Fatalf("Expected 201 Created, got %d. Body: %s", w.Code, w.Body.String())
		}

		// Parse the JSON response
		var response struct {
			Data struct {
				Score int `json:"score"`
			} `json:"data"`
		}
		json.Unmarshal(w.Body.Bytes(), &response)

		if response.Data.Score != 10 {
			t.Errorf("Expected score 10, got %d", response.Data.Score)
		}
	})

	// ---------------------------------------------------------
	// TEST CASE 2: Incorrect Answer
	// ---------------------------------------------------------
	t.Run("Assigns Zero Points for Wrong Answer", func(t *testing.T) {
		payload := SubmitQuizPayload{
			QuizID: quizID,
			Answers: []SubmitAnswerPayload{
				{QuestionID: q1ID, SelectedOption: "a"}, // "a" maps to index 0 (IsCorrect: false)
			},
		}

		body, _ := json.Marshal(payload)
		req, _ := http.NewRequest("POST", "/create_submission", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")

		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		var response struct {
			Data struct {
				Score int `json:"score"`
			} `json:"data"`
		}
		json.Unmarshal(w.Body.Bytes(), &response)

		if response.Data.Score != 0 {
			t.Errorf("Expected score 0, got %d", response.Data.Score)
		}
	})

	// ---------------------------------------------------------
	// TEST CASE 3: Out of Bounds & Security Resilience
	// ---------------------------------------------------------
	t.Run("Resilient to Out of Bounds and Fake IDs", func(t *testing.T) {
		payload := SubmitQuizPayload{
			QuizID: quizID,
			Answers: []SubmitAnswerPayload{
				{QuestionID: q1ID, SelectedOption: "z"}, // Malicious out-of-bounds letter
				{QuestionID: 9999, SelectedOption: "b"}, // Fake Question ID
			},
		}

		body, _ := json.Marshal(payload)
		req, _ := http.NewRequest("POST", "/create_submission", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")

		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		var response struct {
			Data struct {
				Score int `json:"score"`
			} `json:"data"`
		}
		json.Unmarshal(w.Body.Bytes(), &response)

		if response.Data.Score != 0 {
			t.Errorf("Expected score 0 from malicious payload, got %d", response.Data.Score)
		}
	})

	// ---------------------------------------------------------
	// TEST CASE 4: Get User Submissions History
	// ---------------------------------------------------------
	t.Run("Retrieves User Submission History", func(t *testing.T) {
		req, _ := http.NewRequest("GET", "/get_submissions", nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("Expected 200 OK, got %d. Body: %s", w.Code, w.Body.String())
		}

		var response struct {
			Success bool         `json:"success"`
			Data    []Submission `json:"data"`
		}
		json.Unmarshal(w.Body.Bytes(), &response)

		if !response.Success {
			t.Errorf("Expected success to be true")
		}
		if len(response.Data) == 0 {
			t.Errorf("Expected at least 1 submission in history, got %d", len(response.Data))
		}
	})
}

func TestEvaluateAnswer(t *testing.T) {
	cmsStyleQuestion := quiz.Question{
		ID:     67,
		Type:   quiz.TypeMCQ,
		Points: 5,
		// CorrectAnswer intentionally empty (as loaded from Strapi CMS DB before letter derivation)
		Options: []quiz.Option{
			{ID: 501, Text: "Mitochondria", IsCorrect: true},
			{ID: 502, Text: "Ribosome", IsCorrect: false},
			{ID: 503, Text: "Nucleus", IsCorrect: false},
			{ID: 504, Text: "Golgi apparatus", IsCorrect: false},
		},
	}

	multiCorrectQuestion := quiz.Question{
		ID:     68,
		Type:   quiz.TypeMCQ,
		Points: 5,
		Options: []quiz.Option{
			{ID: 601, Text: "ATP", IsCorrect: true},
			{ID: 602, Text: "CO2", IsCorrect: false},
			{ID: 603, Text: "NADH", IsCorrect: true},
		},
	}

	textQuestion := quiz.Question{
		ID:            69,
		Type:          quiz.TypeText,
		Points:        5,
		CorrectAnswer: "Photosynthesis",
	}

	tests := []struct {
		name     string
		question quiz.Question
		selected string
		want     bool
	}{
		{"lowercase letter matches option 0", cmsStyleQuestion, "a", true},
		{"uppercase letter matches option 0", cmsStyleQuestion, "A", true},
		{"wrong letter returns false", cmsStyleQuestion, "b", false},
		{"out of bounds letter returns false", cmsStyleQuestion, "z", false},
		{"numeric option ID matches correct option", cmsStyleQuestion, "501", true},
		{"numeric option ID matches wrong option", cmsStyleQuestion, "502", false},
		{"unknown numeric option ID returns false", cmsStyleQuestion, "9999", false},
		{"exact option text match (case-insensitive)", cmsStyleQuestion, "  mitochondria ", true},
		{"wrong option text returns false", cmsStyleQuestion, "Ribosome", false},
		{"empty selection returns false", cmsStyleQuestion, "   ", false},
		{"multi-correct option a is true", multiCorrectQuestion, "a", true},
		{"multi-correct option c is true", multiCorrectQuestion, "c", true},
		{"multi-correct option b is false", multiCorrectQuestion, "b", false},
		{"text question fallback matches case-insensitively", textQuestion, "photosynthesis", true},
		{"text question fallback rejects wrong answer", textQuestion, "respiration", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := evaluateAnswer(tc.question, tc.selected)
			if got != tc.want {
				t.Errorf("evaluateAnswer(selected=%q) = %v, want %v", tc.selected, got, tc.want)
			}
		})
	}
}

func TestCMSDBSubmissionGradingAndReviewIntegration(t *testing.T) {
	// Separate Student DB and Strapi CMS DB (mirrors Azure production dual-DB architecture)
	studentDB, err := gorm.Open(sqlite.Open("file:student_int_test?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open studentDB: %v", err)
	}
	if err := studentDB.AutoMigrate(&Submission{}, &Answer{}); err != nil {
		t.Fatalf("migrate studentDB: %v", err)
	}

	cmsDB, err := gorm.Open(sqlite.Open("file:cms_int_test?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open cmsDB: %v", err)
	}

	// Create Strapi 5 CMS tables matching db-learnsteer-pg schema
	ddl := []string{
		`CREATE TABLE ls_quizzes (
			id INTEGER PRIMARY KEY,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			title TEXT,
			description TEXT,
			medium TEXT,
			streams TEXT,
			is_mock BOOLEAN DEFAULT 0,
			session_number INTEGER DEFAULT 1,
			duration_min INTEGER DEFAULT 30,
			release_date DATETIME,
			end_date DATETIME,
			marking_scheme_url TEXT,
			wiwarana TEXT,
			wiwarana_url TEXT,
			published_at DATETIME
		)`,
		`CREATE TABLE ls_quizzes_subject_lnk (id INTEGER PRIMARY KEY, quiz_id INTEGER, subject_id INTEGER)`,
		`CREATE TABLE ls_quizzes_unit_lnk (id INTEGER PRIMARY KEY, quiz_id INTEGER, unit_id INTEGER)`,
		`CREATE TABLE ls_quizzes_cmps (id INTEGER PRIMARY KEY, entity_id INTEGER, cmp_id INTEGER, component_type TEXT, field TEXT, "order" REAL)`,
		`CREATE TABLE components_quiz_questions (
			id INTEGER PRIMARY KEY,
			type TEXT,
			text TEXT,
			explanation TEXT,
			wiwarana_image_url TEXT,
			unit_name TEXT,
			points INTEGER,
			"order" INTEGER,
			image_url TEXT
		)`,
		`CREATE TABLE components_quiz_questions_cmps (id INTEGER PRIMARY KEY, entity_id INTEGER, cmp_id INTEGER, component_type TEXT, field TEXT, "order" REAL)`,
		`CREATE TABLE components_quiz_options (
			id INTEGER PRIMARY KEY,
			text TEXT,
			is_correct BOOLEAN,
			label TEXT,
			image_url TEXT
		)`,
	}
	for _, stmt := range ddl {
		if err := cmsDB.Exec(stmt).Error; err != nil {
			t.Fatalf("create cms table failed: %v", err)
		}
	}

	// Seed a published CMS quiz with 2 questions (one letter-a correct, one multi-correct c/d + Wiwarana)
	seedSQL := []string{
		`INSERT INTO ls_quizzes (id, title, description, medium, streams, duration_min, wiwarana, wiwarana_url, published_at)
		 VALUES (21, 'Intro to Cells', 'Bio Science Quiz', 'Sinhala', '["Bio Science"]', 15, 'Overall quiz wiwarana', 'https://cdn.example/wiwarana.pdf', CURRENT_TIMESTAMP)`,
		`INSERT INTO components_quiz_questions (id, type, text, explanation, wiwarana_image_url, points, "order")
		 VALUES (67, 'mcq', 'Powerhouse of the cell?', 'Mitochondria generate ATP via oxidative phosphorylation.', 'https://cdn.example/q67.png', 10, 0)`,
		`INSERT INTO components_quiz_questions (id, type, text, explanation, wiwarana_image_url, points, "order")
		 VALUES (68, 'mcq', 'Select energy carriers', 'ATP and NADH carry energy.', '', 5, 1)`,
		`INSERT INTO ls_quizzes_cmps (id, entity_id, cmp_id, component_type, field, "order") VALUES (1, 21, 67, 'quiz.question', 'questions', 1)`,
		`INSERT INTO ls_quizzes_cmps (id, entity_id, cmp_id, component_type, field, "order") VALUES (2, 21, 68, 'quiz.question', 'questions', 2)`,
		`INSERT INTO components_quiz_options (id, text, is_correct) VALUES (501, 'Mitochondria', 1)`,
		`INSERT INTO components_quiz_options (id, text, is_correct) VALUES (502, 'Ribosome', 0)`,
		`INSERT INTO components_quiz_options (id, text, is_correct) VALUES (503, 'ATP', 1)`,
		`INSERT INTO components_quiz_options (id, text, is_correct) VALUES (504, 'Water', 0)`,
		`INSERT INTO components_quiz_options (id, text, is_correct) VALUES (505, 'NADH', 1)`,
		`INSERT INTO components_quiz_questions_cmps (id, entity_id, cmp_id, field, "order") VALUES (1, 67, 501, 'options', 1)`,
		`INSERT INTO components_quiz_questions_cmps (id, entity_id, cmp_id, field, "order") VALUES (2, 67, 502, 'options', 2)`,
		`INSERT INTO components_quiz_questions_cmps (id, entity_id, cmp_id, field, "order") VALUES (3, 68, 503, 'options', 1)`,
		`INSERT INTO components_quiz_questions_cmps (id, entity_id, cmp_id, field, "order") VALUES (4, 68, 504, 'options', 2)`,
		`INSERT INTO components_quiz_questions_cmps (id, entity_id, cmp_id, field, "order") VALUES (5, 68, 505, 'options', 3)`,
	}
	for _, stmt := range seedSQL {
		if err := cmsDB.Exec(stmt).Error; err != nil {
			t.Fatalf("seed cms data failed: %v", err)
		}
	}

	// Wire services identically to cmd/server/main.go
	quizService := quiz.NewService(studentDB)
	quizService.SetCMSDB(cmsDB)
	quizHandler := quiz.NewHandler(quizService)
	subService := NewService(studentDB)
	subService.SetQuizService(quizService)
	handler := NewHandler(subService)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("userID", uint(42))
		c.Next()
	})
	router.GET("/api/v1/quizzes/:id/start", quizHandler.StartQuiz)
	router.POST("/api/v1/create_submission", handler.SubmitQuiz)
	router.GET("/api/v1/get_submissions", handler.GetMySubmissions)

	// 0. Call GET /api/v1/quizzes/21/start FIRST (simulating a student starting the quiz).
	// This MUST strip answer keys from the student response WITHOUT mutating the cached quiz
	// used later by POST /api/v1/create_submission and GET /api/v1/get_submissions!
	startReq, _ := http.NewRequest("GET", "/api/v1/quizzes/21/start", nil)
	startW := httptest.NewRecorder()
	router.ServeHTTP(startW, startReq)
	if startW.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/quizzes/21/start expected 200, got %d: %s", startW.Code, startW.Body.String())
	}

	// 1. POST /api/v1/submissions with uppercase letter "A" (for Q67) and numeric option ID "505" (for Q68)
	payload := SubmitQuizPayload{
		QuizID: 21,
		Answers: []SubmitAnswerPayload{
			{QuestionID: 67, SelectedOption: "A"},
			{QuestionID: 68, SelectedOption: "505"},
		},
	}
	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest("POST", "/api/v1/create_submission", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/submissions expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var postResp struct {
		Success bool `json:"success"`
		Data    struct {
			SubmissionID uint `json:"submission_id"`
			Score        int  `json:"score"`
			TotalMarks   int  `json:"total_marks"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &postResp); err != nil {
		t.Fatalf("unmarshal POST response: %v", err)
	}
	if postResp.Data.Score != 15 || postResp.Data.TotalMarks != 15 {
		t.Fatalf("expected score=15 and total_marks=15, got score=%d total_marks=%d", postResp.Data.Score, postResp.Data.TotalMarks)
	}

	// 2. GET /api/v1/submissions and verify is_correct, correct_answers, wiwarana, and quiz metadata
	getReq, _ := http.NewRequest("GET", "/api/v1/get_submissions", nil)
	getW := httptest.NewRecorder()
	router.ServeHTTP(getW, getReq)

	if getW.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/submissions expected 200, got %d: %s", getW.Code, getW.Body.String())
	}

	var getResp struct {
		Success bool                    `json:"success"`
		Data    []SubmissionResponseDTO `json:"data"`
	}
	if err := json.Unmarshal(getW.Body.Bytes(), &getResp); err != nil {
		t.Fatalf("unmarshal GET response: %v", err)
	}
	if len(getResp.Data) != 1 {
		t.Fatalf("expected 1 submission, got %d", len(getResp.Data))
	}

	sub := getResp.Data[0]
	if sub.Score != 15 || sub.TotalMarks != 15 {
		t.Errorf("expected submission score=15 and total_marks=15, got score=%d total_marks=%d", sub.Score, sub.TotalMarks)
	}
	if sub.QuizTitle != "Intro to Cells" || sub.Wiwarana != "Overall quiz wiwarana" || sub.WiwaranaURL != "https://cdn.example/wiwarana.pdf" {
		t.Errorf("expected quiz-level metadata & wiwarana hydrated from CMS DB, got %+v", sub)
	}
	if len(sub.Answers) != 2 {
		t.Fatalf("expected 2 answers, got %d", len(sub.Answers))
	}

	// Verify Q67 answer
	a0 := sub.Answers[0]
	if !a0.IsCorrect {
		t.Errorf("expected Q67 ('A') to be marked is_correct=true")
	}
	if a0.CorrectAnswer != "Mitochondria" || len(a0.CorrectAnswers) != 1 || a0.CorrectAnswers[0].ID != 501 {
		t.Errorf("unexpected Q67 correct answers: %+v / %q", a0.CorrectAnswers, a0.CorrectAnswer)
	}
	if a0.Wiwarana != "Mitochondria generate ATP via oxidative phosphorylation." || a0.WiwaranaImageURL != "https://cdn.example/q67.png" {
		t.Errorf("unexpected Q67 wiwarana: %q / %q", a0.Wiwarana, a0.WiwaranaImageURL)
	}

	// Verify Q68 multi-correct answer
	a1 := sub.Answers[1]
	if !a1.IsCorrect {
		t.Errorf("expected Q68 ('505') to be marked is_correct=true")
	}
	if len(a1.CorrectAnswers) != 2 {
		t.Errorf("expected 2 correct answers for Q68, got %+v", a1.CorrectAnswers)
	}
}
