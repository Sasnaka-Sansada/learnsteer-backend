package auth

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/patrickmn/go-cache"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/middleware"
	"gorm.io/gorm"
)

const (
	resetPairCooldown      = 60 * time.Second
	resetEmailLimitWindow  = 15 * time.Minute
	resetEmailMaxRequests  = 3
	resetIPLimitWindow     = 15 * time.Minute
	resetIPMaxRequests     = 10
	genericResetOKMessage  = "If an account with that email exists, a password reset link has been sent."
)

// Handler holds the service dependency
type Handler struct {
	service      *Service
	resetMu      sync.Mutex
	resetLimiter *cache.Cache
}

// ---------------------------------------------------------------------------
// Request DTOs
// ---------------------------------------------------------------------------

// CreateStudentRequest — Collect essential data to get a student learning
type CreateStudentRequest struct {
	FirstName      string `json:"first_name" binding:"required"`
	LastName       string `json:"last_name" binding:"required"`
	Email          string `json:"email" binding:"required,email"`
	Password       string `json:"password" binding:"required,min=6"`
	NIC            string `json:"nic" binding:"required"`
	WhatsappNumber string `json:"whatsapp_number" binding:"required"`
	Stream         string `json:"stream" binding:"required"`  // Bio Science, Physical Science, Commerce, Technology, Arts
	Medium         string `json:"medium" binding:"required"`  // Sinhala, Tamil, English
}

// UpdateStudentRequest — Profile completion, collected post-login (all optional)
type UpdateStudentRequest struct {
	FirstName      string      `json:"first_name"`
	LastName       string      `json:"last_name"`
	Phone          string      `json:"phone"`
	WhatsappNumber string      `json:"whatsapp_number"`
	District       string      `json:"district"`
	School         string      `json:"school"`
	City           string      `json:"city"`
	Stream         string      `json:"stream"`
	Medium         string      `json:"medium"`
	ALYear         string      `json:"al_year"`
	ALBatch        string      `json:"al_batch"`
	ExamYear       interface{} `json:"exam_year"`
	ALAttempt      string      `json:"al_attempt"`
	DateOfBirth    string      `json:"date_of_birth"`
	Gender         string      `json:"gender"`
	GuardianPhone  string      `json:"guardian_phone"`
	Picture        string      `json:"picture"`
	RemovePicture  bool        `json:"remove_picture"`
}

// LoginRequest accepts Nickname, Email, or NIC as the identifier
type LoginRequest struct {
	Identifier string `json:"identifier" binding:"required"` // Nickname, Email, or NIC
	Password   string `json:"password" binding:"required"`
}

type GoogleAuthRequest struct {
	IDToken string `json:"id_token" binding:"required"`
}

// CheckNICRequest matches the incoming JSON payload exactly
type CheckNICRequest struct {
	NIC string `json:"NIC" binding:"required"`
}

type VerifyPasswordRequest struct {
	NIC      string `json:"NIC" binding:"required"`
	Password string `json:"password" binding:"required"`
}

// UserProfileResponse is a safe DTO that hides internal fields
type UserProfileResponse struct {
	StudentID      string `json:"student_id"`
	Nickname       string `json:"nickname"`
	FirstName      string `json:"first_name"`
	LastName       string `json:"last_name"`
	Email          string `json:"email"`
	NIC            string `json:"nic"`
	WhatsappNumber string `json:"whatsapp_number"`
	Phone          string `json:"phone"`
	School         string `json:"school"`
	District       string `json:"district"`
	City           string `json:"city"`
	Stream         string `json:"stream"`
	Medium         string `json:"medium"`
	ALYear         string `json:"al_year"`
	ALAttempt      string `json:"al_attempt"`
	DateOfBirth    string `json:"date_of_birth"`
	Gender         string `json:"gender"`
	GuardianPhone  string `json:"guardian_phone"`
	Role           string `json:"role"`
}

type CreateTicketRequest struct {
	NIC       string `json:"nic"`
	StudentID string `json:"student_id"`
}

type ExchangeTicketRequest struct {
	Ticket string `json:"ticket" binding:"required"`
}

type ForgotPasswordRequest struct {
	Email string `json:"email" binding:"required,email"`
}

type VerifyResetTokenRequest struct {
	Token string `json:"token" binding:"required"`
}

type ResetPasswordRequest struct {
	Token       string `json:"token" binding:"required"`
	NewPassword string `json:"new_password" binding:"required,min=6"`
}

// NewHandler initializes the auth handler
func NewHandler(service *Service) *Handler {
	return &Handler{
		service:      service,
		resetLimiter: cache.New(60*time.Second, 5*time.Minute),
	}
}

// RegisterRoutes sets up the API endpoints for the auth module
func (h *Handler) RegisterRoutes(r *gin.RouterGroup) {
	authGroup := r.Group("/auth")
	{
		// Public routes
		authGroup.POST("/create-student", h.CreateStudent)
		authGroup.POST("/login", h.Login)
		authGroup.POST("/google", h.GoogleAuth)
		authGroup.POST("/webhook/google-sheets", h.HandleGoogleSheetWebhook)
		authGroup.POST("/check-nic", h.CheckNIC)
		authGroup.POST("/verify-password", h.VerifyPassword)
		authGroup.POST("/forgot-password", h.ForgotPassword)
		authGroup.POST("/verify-reset-token", h.VerifyResetToken)
		authGroup.POST("/reset-password", h.ResetPassword)
		authGroup.GET("/profile/:student_id", h.GetProfile)
		// The React app calls this to trade the ticket for a JWT
		authGroup.POST("/exchange", h.ExchangeSSOTicket)

		// Protected routes (require JWT)
		protectedAuth := authGroup.Group("")
		protectedAuth.Use(middleware.RequireAuth())
		{
			protectedAuth.GET("/me", h.GetMe)
			protectedAuth.PUT("/update-student", h.UpdateStudent)
			protectedAuth.PUT("/profile", h.UpdateStudent)
			protectedAuth.POST("/logout", h.Logout)
		}
	}

	// The B2B Server-to-Server Group
	b2bGroup := r.Group("/b2b")
	// Protect this entire group with the API Key middleware
	b2bGroup.Use(middleware.RequireAPIKey())
	{
		// The Node.js server calls this
		b2bGroup.POST("/tickets", h.CreateB2BTicket)
	}
}

// ---------------------------------------------------------------------------
// Create Student (replaces Register)
// ---------------------------------------------------------------------------

// CreateStudent handles creating a new student account
func (h *Handler) CreateStudent(c *gin.Context) {
	var req CreateStudentRequest

	// 1. Validate JSON payload
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request: " + err.Error()})
		return
	}

	// 2. Map Request JSON to Service DTO
	dto := CreateStudentDTO{
		FirstName:      req.FirstName,
		LastName:       req.LastName,
		Email:          req.Email,
		Password:       req.Password,
		NIC:            req.NIC,
		WhatsappNumber: req.WhatsappNumber,
		Stream:         req.Stream,
		Medium:         req.Medium,
	}

	// 3. Call Service Logic
	user, err := h.service.CreateStudent(dto)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 4. Auto-login: Generate JWT so the student can start immediately
	token, err := h.service.generateJWT(*user)
	if err != nil {
		// User was created but token generation failed — still a success
		c.JSON(http.StatusCreated, gin.H{
			"success":    true,
			"message":    fmt.Sprintf("Welcome to LearnSteer, %s!", user.Nickname),
			"student_id": user.StudentID,
			"nickname":   user.Nickname,
		})
		return
	}

	_, _ = h.service.RecordLogin(user, token, "signup", c.ClientIP(), c.Request.UserAgent())

	c.JSON(http.StatusCreated, gin.H{
		"success":    true,
		"message":    fmt.Sprintf("Welcome to LearnSteer, %s!", user.Nickname),
		"student_id": user.StudentID,
		"nickname":   user.Nickname,
		"token":      token,
		"type":       "Bearer",
	})
}

// ---------------------------------------------------------------------------
// Update Student (profile completion)
// ---------------------------------------------------------------------------

// UpdateStudent handles updating a student's profile data post-login
func (h *Handler) UpdateStudent(c *gin.Context) {
	var req UpdateStudentRequest

	// 1. Validate JSON payload
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request: " + err.Error()})
		return
	}

	// 2. Extract user ID from JWT context
	uid, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	// Convert user_id from JWT claims (float64 from JSON) to uint
	var userID uint
	switch v := uid.(type) {
	case float64:
		userID = uint(v)
	case uint:
		userID = v
	case int:
		userID = uint(v)
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Invalid user identity"})
		return
	}

	// 3. Map to DTO
	alYear := req.ALYear
	if alYear == "" && req.ALBatch != "" {
		alYear = req.ALBatch
	}
	if alYear == "" && req.ExamYear != nil {
		switch v := req.ExamYear.(type) {
		case string:
			alYear = v
		case float64:
			alYear = fmt.Sprintf("%.0f", v)
		case int:
			alYear = fmt.Sprintf("%d", v)
		}
	}

	phone := req.Phone
	if phone == "" && req.WhatsappNumber != "" {
		phone = req.WhatsappNumber
	}

	whatsappNumber := req.WhatsappNumber
	if whatsappNumber == "" && req.Phone != "" {
		whatsappNumber = req.Phone
	}

	dto := UpdateStudentDTO{
		FirstName:      req.FirstName,
		LastName:       req.LastName,
		Phone:          phone,
		WhatsappNumber: whatsappNumber,
		District:       req.District,
		School:         req.School,
		City:           req.City,
		Stream:         req.Stream,
		Medium:         req.Medium,
		ALYear:         alYear,
		ALAttempt:      req.ALAttempt,
		DateOfBirth:    req.DateOfBirth,
		Gender:         req.Gender,
		GuardianPhone:  req.GuardianPhone,
		Picture:        req.Picture,
		RemovePicture:  req.RemovePicture,
	}

	// Stream and medium are inside the login token. When the request sends
	// either, remember the saved values so a fresh token is issued only if
	// they really change (the profile page sends both on every save).
	var before *User
	if dto.Stream != "" || dto.Medium != "" {
		if u, err := h.service.GetUserByID(userID); err == nil {
			before = u
		} else {
			log.Printf("⚠️ Could not load user %d before profile update: %v", userID, err)
		}
	}

	// 4. Call Service Logic
	if err := h.service.UpdateStudent(userID, dto); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	resp := gin.H{
		"success": true,
		"message": "Profile updated successfully",
	}

	// 5. If the saved stream or medium changed, return a fresh token (same
	// claims and expiry as login) built from the saved row. Values are
	// compared exactly as stored. The old token is not revoked; it expires
	// on its own. No change: the old two-field response.
	if before != nil {
		user, err := h.service.GetUserByID(userID)
		if err != nil {
			log.Printf("⚠️ Could not reload user %d after profile update: %v", userID, err)
		} else if user.Stream != before.Stream || user.Medium != before.Medium {
			if token, err := h.service.TokenForUser(*user); err != nil {
				log.Printf("⚠️ Token refresh after profile update failed for user %d: %v", userID, err)
			} else {
				addFreshToken(c, h.service, resp, user, token)
			}
		}
	}

	c.JSON(http.StatusOK, resp)
}

// addFreshToken records a session for the new token (like login) and adds
// token, type and user to the profile update response.
func addFreshToken(c *gin.Context, svc *Service, resp gin.H, user *User, token string) {
	_, _ = svc.RecordLogin(user, token, "profile_update", c.ClientIP(), c.Request.UserAgent())
	resp["token"] = token
	resp["type"] = "Bearer"
	resp["user"] = gin.H{
		"student_id": user.StudentID,
		"nickname":   user.Nickname,
		"first_name": user.FirstName,
		"last_name":  user.LastName,
		"email":      user.Email,
		"role":       user.Role,
		"medium":     user.Medium,
		"stream":     user.Stream,
		"picture":    user.Picture,
	}
}

// ---------------------------------------------------------------------------
// Login (accepts Nickname, Email, or NIC)
// ---------------------------------------------------------------------------

// Login handles user authentication and JWT generation
func (h *Handler) Login(c *gin.Context) {
	var req LoginRequest

	// 1. Validate JSON payload
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request: " + err.Error()})
		return
	}

	// 2. Call Service to get Token (accepts student_id, nickname, email, or NIC)
	token, user, err := h.service.Login(req.Identifier, req.Password)
	if err != nil {
		log.Printf("⚠️ Login failed for identifier '%s': %v", req.Identifier, err)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid credentials"})
		return
	}

	_, _ = h.service.RecordLogin(user, token, "password", c.ClientIP(), c.Request.UserAgent())

	// 3. Return Token and safe user info
	c.JSON(http.StatusOK, gin.H{
		"token": token,
		"type":  "Bearer",
		"user": gin.H{
			"student_id": user.StudentID,
			"nickname":   user.Nickname,
			"first_name": user.FirstName,
			"last_name":  user.LastName,
			"email":      user.Email,
			"role":       user.Role,
			"medium":     user.Medium,
			"stream":     user.Stream,
		},
	})
}

// GoogleAuth handles authentication using Google ID tokens
func (h *Handler) GoogleAuth(c *gin.Context) {
	var req GoogleAuthRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request: missing or invalid id_token"})
		return
	}

	token, user, err := h.service.GoogleLogin(c.Request.Context(), req.IDToken)
	if err != nil {
		log.Printf("⚠️ Google login failed: %v", err)
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}

	_, _ = h.service.RecordLogin(user, token, "google", c.ClientIP(), c.Request.UserAgent())

	c.JSON(http.StatusOK, gin.H{
		"token": token,
		"type":  "Bearer",
		"user": gin.H{
			"student_id": user.StudentID,
			"nickname":   user.Nickname,
			"first_name": user.FirstName,
			"last_name":  user.LastName,
			"email":      user.Email,
			"role":       user.Role,
			"medium":     user.Medium,
			"stream":     user.Stream,
			"picture":    user.Picture,
		},
	})
}

// ---------------------------------------------------------------------------
// Check NIC
// ---------------------------------------------------------------------------

// CheckNIC responds to the frontend with success and exists boolean
func (h *Handler) CheckNIC(c *gin.Context) {
	var req CheckNICRequest

	// 1. Bind the incoming JSON
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "Valid NIC is required in the payload",
		})
		return
	}

	// Fetch the user
	user, err := h.service.GetUserByNIC(req.NIC)

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// NIC does not exist
			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"exists":  false,
			})
			return
		}
		// Some other database error
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"error":   "Internal server error",
		})
		return
	}

	// NIC exists. Construct the response.
	c.JSON(http.StatusOK, gin.H{
		"success":      true,
		"exists":       true,
		"student_id":   user.StudentID,
		"nickname":     user.Nickname,
		"has_password": user.PasswordHash != "",
	})
}

// ---------------------------------------------------------------------------
// Verify Password
// ---------------------------------------------------------------------------

// VerifyPassword responds to the microservice indicating if the credentials are valid
func (h *Handler) VerifyPassword(c *gin.Context) {
	var req VerifyPasswordRequest

	// 1. Bind the JSON payload
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "Both NIC and password are required in the payload",
		})
		return
	}

	// 2. Check the credentials via the service
	isValid, err := h.service.VerifyPasswordByNIC(req.NIC, req.Password)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"error":   "Internal server error while verifying credentials",
		})
		return
	}

	// 3. Return the exact verification status
	c.JSON(http.StatusOK, gin.H{
		"success":  true,
		"is_valid": isValid,
	})
}

// ---------------------------------------------------------------------------
// Get Current Authenticated Profile
// ---------------------------------------------------------------------------

// GetMe fetches the authenticated user's profile
func (h *Handler) GetMe(c *gin.Context) {
	var userID uint
	if uid, exists := c.Get("user_id"); exists {
		switch v := uid.(type) {
		case float64:
			userID = uint(v)
		case uint:
			userID = v
		case int:
			userID = uint(v)
		}
	} else if uidAlt, existsAlt := c.Get("userID"); existsAlt {
		switch v := uidAlt.(type) {
		case float64:
			userID = uint(v)
		case uint:
			userID = v
		case int:
			userID = uint(v)
		}
	}

	var user *User
	var err error
	if userID > 0 {
		user, err = h.service.GetUserByID(userID)
	} else if studentID, exists := c.Get("student_id"); exists && studentID != "" {
		user, err = h.service.GetUserByStudentID(studentID.(string))
	}

	if err != nil || user == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "User profile not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"id":              user.ID,
		"student_id":      user.StudentID,
		"nickname":        user.Nickname,
		"first_name":      user.FirstName,
		"last_name":       user.LastName,
		"email":           user.Email,
		"nic":             user.NIC,
		"whatsapp_number": user.WhatsappNumber,
		"phone":           user.Phone,
		"school":          user.School,
		"district":        user.District,
		"city":            user.City,
		"stream":          user.Stream,
		"medium":          user.Medium,
		"al_year":         user.ALYear,
		"al_attempt":      user.ALAttempt,
		"date_of_birth":   user.DateOfBirth,
		"gender":          user.Gender,
		"guardian_phone":  user.GuardianPhone,
		"picture":         user.Picture,
		"pending_picture": user.PendingPicture,
		"picture_status":  user.PictureStatus,
		"role":            user.Role,
	})
}

// ---------------------------------------------------------------------------
// Get Profile (by Student ID)
// ---------------------------------------------------------------------------

// GetProfile fetches a user's safe profile data by their Student ID
func (h *Handler) GetProfile(c *gin.Context) {
	// 1. Extract the student_id from the URL path parameter
	studentID := c.Param("student_id")
	if studentID == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "Student ID parameter is required",
		})
		return
	}

	// 2. Fetch the user using the student ID
	user, err := h.service.GetUserByStudentID(studentID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{
				"success": false,
				"error":   "User profile not found",
			})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"error":   "Internal server error",
		})
		return
	}

	// 3. Map the database model to our safe DTO
	safeProfile := UserProfileResponse{
		StudentID:      user.StudentID,
		Nickname:       user.Nickname,
		FirstName:      user.FirstName,
		LastName:       user.LastName,
		Email:          user.Email,
		NIC:            user.NIC,
		WhatsappNumber: user.WhatsappNumber,
		Phone:          user.Phone,
		School:         user.School,
		District:       user.District,
		City:           user.City,
		Stream:         user.Stream,
		Medium:         user.Medium,
		ALYear:         user.ALYear,
		ALAttempt:      user.ALAttempt,
		DateOfBirth:    user.DateOfBirth,
		Gender:         user.Gender,
		GuardianPhone:  user.GuardianPhone,
		Role:           user.Role,
	}

	// 4. Return the secure data
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    safeProfile,
	})
}

// ---------------------------------------------------------------------------
// B2B SSO Tickets
// ---------------------------------------------------------------------------

// CreateB2BTicket is called by external servers (e.g. Node.js backend)
func (h *Handler) CreateB2BTicket(c *gin.Context) {
	var req CreateTicketRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	if req.NIC == "" && req.StudentID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Either nic or student_id is required in the payload"})
		return
	}

	var user *User
	var err error
	if req.StudentID != "" {
		user, err = h.service.GetUserByStudentID(req.StudentID)
	} else {
		user, err = h.service.GetUserByNIC(req.NIC)
	}

	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Student not found"})
		return
	}

	ticket, err := h.service.GenerateSSOTicket(user.StudentID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to generate ticket"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"ticket":  ticket,
		"expires": 60, // Tell the client they have 60 seconds to use it
	})
}

// ExchangeSSOTicket is called by your React frontend
func (h *Handler) ExchangeSSOTicket(c *gin.Context) {
	var req ExchangeTicketRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Ticket is required"})
		return
	}

	// 1. Consume the ticket
	user, err := h.service.ConsumeSSOTicket(req.Ticket)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"error":   err.Error(),
		})
		return
	}

	// 2. Generate the real Go JWT
	token, err := h.service.generateJWT(*user)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to generate session"})
		return
	}

	_, _ = h.service.RecordLogin(user, token, "sso", c.ClientIP(), c.Request.UserAgent())

	// 3. Return the token and safe user data to React
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"token":   token,
		"user": gin.H{
			"student_id": user.StudentID,
			"nickname":   user.Nickname,
			"role":       user.Role,
		},
	})
}

// Logout invalidates the caller's current Bearer JWT and records logout metadata in user_sessions.
// Accepts an empty body (Content-Length: 0) with Content-Type: application/json.
func (h *Handler) Logout(c *gin.Context) {
	uid, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	var userID uint
	switch v := uid.(type) {
	case float64:
		userID = uint(v)
	case uint:
		userID = v
	case int:
		userID = uint(v)
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Invalid user identity"})
		return
	}

	rawToken, _ := c.Get("raw_token")
	tokenStr, _ := rawToken.(string)
	studentID, _ := c.Get("student_id")
	studentIDStr, _ := studentID.(string)

	var tokenIAT, tokenExp int64
	if v, ok := c.Get("token_iat"); ok {
		tokenIAT, _ = v.(int64)
	}
	if v, ok := c.Get("token_exp"); ok {
		tokenExp, _ = v.(int64)
	}

	session, err := h.service.RecordLogout(userID, studentIDStr, tokenStr, c.ClientIP(), c.Request.UserAgent(), tokenIAT, tokenExp)
	if err != nil {
		log.Printf("⚠️ Logout failed for user %d: %v", userID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to record logout"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success":       true,
		"message":       "Logged out successfully",
		"logged_out_at": session.LogoutAt,
	})
}

// allowPasswordReset checks per-(IP, email), overall per-email, and overall per-IP limits.
// Limits are kept in per-instance memory.
func (h *Handler) allowPasswordReset(ip, normalizedEmail string) bool {
	h.resetMu.Lock()
	defer h.resetMu.Unlock()

	pairKey := fmt.Sprintf("pwdreset:pair:%s:%s", ip, normalizedEmail)
	emailKey := fmt.Sprintf("pwdreset:email:%s", normalizedEmail)
	ipKey := fmt.Sprintf("pwdreset:ip:%s", ip)

	if _, found := h.resetLimiter.Get(pairKey); found {
		return false
	}

	emailCount := 0
	if raw, found := h.resetLimiter.Get(emailKey); found {
		if c, ok := raw.(int); ok {
			emailCount = c
		}
	}
	if emailCount >= resetEmailMaxRequests {
		return false
	}

	ipCount := 0
	if raw, found := h.resetLimiter.Get(ipKey); found {
		if c, ok := raw.(int); ok {
			ipCount = c
		}
	}
	if ipCount >= resetIPMaxRequests {
		return false
	}

	h.resetLimiter.Set(pairKey, true, resetPairCooldown)
	if emailCount == 0 {
		h.resetLimiter.Set(emailKey, 1, resetEmailLimitWindow)
	} else {
		_, _ = h.resetLimiter.IncrementInt(emailKey, 1)
	}
	if ipCount == 0 {
		h.resetLimiter.Set(ipKey, 1, resetIPLimitWindow)
	} else {
		_, _ = h.resetLimiter.IncrementInt(ipKey, 1)
	}

	return true
}

// ForgotPassword initiates a password reset email if the account exists.
// Always returns the same generic 200 response on valid, rate-allowed requests even if sending fails.
func (h *Handler) ForgotPassword(c *gin.Context) {
	var req ForgotPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Valid email is required"})
		return
	}

	normalizedEmail := strings.TrimSpace(strings.ToLower(req.Email))
	if !h.allowPasswordReset(c.ClientIP(), normalizedEmail) {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "Too many password reset requests. Please try again later."})
		return
	}

	if err := h.service.RequestPasswordReset(normalizedEmail); err != nil {
		log.Printf("❌ ForgotPassword error for '%s': %v", normalizedEmail, err)
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": genericResetOKMessage,
	})
}

// VerifyResetToken checks whether a password reset token is still valid and unused.
// Uses POST with the token in the JSON body so tokens are not written to request URL logs.
func (h *Handler) VerifyResetToken(c *gin.Context) {
	var req VerifyResetTokenRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"valid": false, "error": "Reset token is required"})
		return
	}
	if err := h.service.VerifyPasswordResetToken(req.Token); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"valid": false, "error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"valid": true})
}

// ResetPassword completes the password reset flow using the emailed token and a new password.
func (h *Handler) ResetPassword(c *gin.Context) {
	var req ResetPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Token and a new password (min 6 characters) are required"})
		return
	}

	if err := h.service.ResetPassword(req.Token, req.NewPassword); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Password has been reset successfully. You can now log in with your new password.",
	})
}