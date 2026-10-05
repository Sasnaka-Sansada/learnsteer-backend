package auth

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/middleware"
	"gorm.io/gorm"
)

// Handler holds the service dependency
type Handler struct {
	service *Service
}

// CheckNICRequest matches the incoming JSON payload exactly
type CheckNICRequest struct {
	NIC string `json:"NIC" binding:"required"`
}

type VerifyPasswordRequest struct {
	NIC      string `json:"NIC" binding:"required"`
	Password string `json:"password" binding:"required"`
}

// UserProfileResponse is a safe DTO (Data Transfer Object) that hides the password hash
type UserProfileResponse struct {
	FirstName      string `json:"first_name"`
	LastName       string `json:"last_name"`
	Email          string `json:"email"`
	NIC            string `json:"nic"`
	WhatsappNumber string `json:"whatsapp_number"`
	School         string `json:"school"`
	District       string `json:"district"`
	Stream         string `json:"stream"`
	Medium         string `json:"medium"`
	ALBatch        string `json:"al_batch"`
	ALAttempt      string `json:"al_attempt"`
	Role           string `json:"role"`
}

type CreateTicketRequest struct {
	NIC string `json:"nic" binding:"required"`
}

type ExchangeTicketRequest struct {
	Ticket string `json:"ticket" binding:"required"`
}

// NewHandler initializes the auth handler
func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

// RegisterRoutes sets up the API endpoints for the auth module
func (h *Handler) RegisterRoutes(r *gin.RouterGroup) {
	authGroup := r.Group("/auth")
	{
		authGroup.POST("/register", h.Register)
		authGroup.POST("/login", h.Login)
		authGroup.POST("/google", h.GoogleAuth)
		authGroup.POST("/logout", h.Logout)
		authGroup.GET("/me", h.Me)
		authGroup.POST("/webhook/google-sheets", h.HandleGoogleSheetWebhook)
		authGroup.POST("/check-nic", h.CheckNIC)
		authGroup.POST("/verify-password", h.VerifyPassword)
		authGroup.GET("/profile/:nic", h.GetProfile)
		authGroup.PUT("/profile", h.UpdateProfile)
		authGroup.POST("/profile", h.UpdateProfile)
		// The React app calls this to trade the ticket for a JWT
		authGroup.POST("/exchange", h.ExchangeSSOTicket)
	}

	// Session routes for root group compatibility (/api/me and /api/auth/logout)
	r.GET("/me", h.Me)
	r.POST("/logout", h.Logout)

	// The B2B Server-to-Server Group
	b2bGroup := r.Group("/b2b")
	// Protect this entire group with the API Key middleware
	b2bGroup.Use(middleware.RequireAPIKey())
	{
		// The Node.js server calls this
		b2bGroup.POST("/tickets", h.CreateB2BTicket)
	}
}

// RegisterRequest defines the JSON payload for user registration
type RegisterRequest struct {
	// Flexible fields for simple frontend apps
	Name  string `json:"name"`
	Phone string `json:"phone"`

	// Identity & Security
	Email     string `json:"email" binding:"required,email"`
	Password  string `json:"password" binding:"required,min=6"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`

	// Demographic Data (Optional)
	ExamYear int    `json:"exam_year"` // e.g., 2025
	Stream   string `json:"stream"`    // e.g., "Physical Science"
	District string `json:"district"`  // e.g., "Gampaha"
	School   string `json:"school"`    // e.g., "Royal College"
}

// LoginRequest defines the JSON payload for user login
type LoginRequest struct {
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required"`
}

// Register handles creating a new student account
func (h *Handler) Register(c *gin.Context) {
	var req RegisterRequest

	// 1. Validate JSON payload
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request: " + err.Error()})
		return
	}

	// Derive FirstName/LastName from Name if not directly provided
	if req.FirstName == "" && req.Name != "" {
		parts := strings.SplitN(strings.TrimSpace(req.Name), " ", 2)
		req.FirstName = parts[0]
		if len(parts) > 1 {
			req.LastName = parts[1]
		}
	}
	if req.FirstName == "" {
		req.FirstName = req.Email
	}

	// 2. Map Request JSON to Service DTO
	dto := RegisterDTO{
		Email:     req.Email,
		Password:  req.Password,
		FirstName: req.FirstName,
		LastName:  req.LastName,
		ExamYear:  req.ExamYear,
		Stream:    req.Stream,
		District:  req.District,
		School:    req.School,
		Phone:     req.Phone,
	}

	// 3. Call Service Logic
	if err := h.service.Register(dto); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusCreated, gin.H{"message": "User registered successfully"})
}

// Login handles user authentication and JWT generation
func (h *Handler) Login(c *gin.Context) {
	var req LoginRequest

	// 1. Validate JSON payload
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request: " + err.Error()})
		return
	}

	// 2. Call Service to get Token
	token, err := h.service.Login(req.Email, req.Password)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid email or password"})
		return
	}

	// Set HTTP-only session cookie for frontend cookie-based authentication
	c.SetCookie("session_token", token, 86400, "/", "", false, true)

	// 3. Return Token
	c.JSON(http.StatusOK, gin.H{
		"token": token,
		"type":  "Bearer",
	})
}

type GoogleAuthRequest struct {
	IDToken string `json:"id_token" binding:"required"`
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
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}

	// Set HTTP-only session cookie for frontend cookie-based authentication
	c.SetCookie("session_token", token, 86400, "/", "", false, true)

	c.JSON(http.StatusOK, gin.H{
		"token": token,
		"type":  "Bearer",
		"user":  user,
	})
}

// Logout clears the HTTP-only session cookie
func (h *Handler) Logout(c *gin.Context) {
	c.SetCookie("session_token", "", -1, "/", "", false, true)
	c.JSON(http.StatusOK, gin.H{"message": "Logged out successfully"})
}

// Me fetches the active authenticated user profile from Bearer header or session_token cookie
func (h *Handler) Me(c *gin.Context) {
	var tokenString string

	// 1. Try Authorization header
	authHeader := c.GetHeader("Authorization")
	if strings.HasPrefix(authHeader, "Bearer ") {
		tokenString = strings.TrimPrefix(authHeader, "Bearer ")
	} else {
		// 2. Try session_token cookie
		cookie, err := c.Cookie("session_token")
		if err == nil {
			tokenString = cookie
		}
	}

	if tokenString == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "JWT_SECRET not configured"})
		return
	}

	token, err := jwt.Parse(tokenString, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		return []byte(secret), nil
	})

	if err != nil || !token.Valid {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	subVal, ok := claims["sub"]
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	var user User
	if err := h.service.db.First(&user, subVal).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "User profile not found"})
		return
	}

	name := strings.TrimSpace(user.FirstName + " " + user.LastName)
	if name == "" {
		name = user.Email
	}
	phone := user.WhatsappNumber

	c.JSON(http.StatusOK, gin.H{
		"id":              user.ID,
		"email":           user.Email,
		"first_name":      user.FirstName,
		"last_name":       user.LastName,
		"name":            name,
		"phone":           phone,
		"whatsapp_number": user.WhatsappNumber,
		"role":            user.Role,
		"picture":         user.Picture,
		"nic":             user.NIC,
		"exam_year":       user.ExamYear,
		"stream":          user.Stream,
		"district":        user.District,
		"school":          user.School,
	})
}

// CheckNIC responds to the frontend with success and exists boolean
func (h *Handler) CheckNIC(c *gin.Context) {
	var req CheckNICRequest

	// 1. Bind the incoming JSON
	if err := c.ShouldBindJSON(&req); err != nil {
		// Return 400 Bad Request if the JSON is malformed or NIC is missing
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
		"success":       true,
		"exists":        true,
		"has_password":  user.PasswordHash != "",
	})
}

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

// GetProfile fetches a user's safe profile data by their NIC
func (h *Handler) GetProfile(c *gin.Context) {
	// 1. Extract the NIC from the URL path parameter (e.g., /profile/200112345678)
	nic := c.Param("nic")
	if nic == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "NIC parameter is required",
		})
		return
	}

	// 2. Fetch the user using your existing service method
	user, err := h.service.GetUserByNIC(nic)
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
		FirstName:      user.FirstName,
		LastName:       user.LastName,
		Email:          user.Email,
		NIC:            user.NIC,
		WhatsappNumber: user.WhatsappNumber,
		School:         user.School,
		District:       user.District,
		Stream:         user.Stream,
		Medium:         user.Medium,
		ALBatch:        user.ALBatch,
		ALAttempt:      user.ALAttempt,
		Role:           user.Role,
	}

	// 4. Return the secure data
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    safeProfile,
	})
}

// CreateB2BTicket is called by the external Node.js server
func (h *Handler) CreateB2BTicket(c *gin.Context) {
	var req CreateTicketRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "NIC is required"})
		return
	}

	// In a real B2B system, you might also verify the NIC exists here first
	ticket, err := h.service.GenerateSSOTicket(req.NIC)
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

	// 2. Generate the real Go JWT using your existing method!
	token, err := h.service.generateJWT(*user)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to generate session"})
		return
	}

	// 3. Return the token and safe user data to React
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"token":   token,
		"user": gin.H{
			"nic":  user.NIC,
			"role": user.Role,
		},
	})
}

func (h *Handler) UpdateProfile(c *gin.Context) {
	var tokenString string
	authHeader := c.GetHeader("Authorization")
	if strings.HasPrefix(authHeader, "Bearer ") {
		tokenString = strings.TrimPrefix(authHeader, "Bearer ")
	} else {
		cookie, err := c.Cookie("session_token")
		if err == nil {
			tokenString = cookie
		}
	}

	if tokenString == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	secret := os.Getenv("JWT_SECRET")
	token, err := jwt.Parse(tokenString, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		return []byte(secret), nil
	})

	if err != nil || !token.Valid {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	subVal, ok := claims["sub"]
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized subject"})
		return
	}

	userIDFloat, ok := subVal.(float64)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid user ID"})
		return
	}

	var dto UpdateProfileDTO
	if err := c.ShouldBindJSON(&dto); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid payload: " + err.Error()})
		return
	}

	updatedUser, err := h.service.UpdateProfile(uint(userIDFloat), dto)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	name := strings.TrimSpace(updatedUser.FirstName + " " + updatedUser.LastName)
	if name == "" {
		name = updatedUser.Email
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "Profile updated successfully",
		"user": gin.H{
			"id":              updatedUser.ID,
			"email":           updatedUser.Email,
			"first_name":      updatedUser.FirstName,
			"last_name":       updatedUser.LastName,
			"name":            name,
			"phone":           updatedUser.WhatsappNumber,
			"whatsapp_number": updatedUser.WhatsappNumber,
			"role":            updatedUser.Role,
			"picture":         updatedUser.Picture,
			"nic":             updatedUser.NIC,
			"exam_year":       updatedUser.ExamYear,
			"stream":          updatedUser.Stream,
			"district":        updatedUser.District,
			"school":          updatedUser.School,
			"medium":          updatedUser.Medium,
			"al_batch":        updatedUser.ALBatch,
			"al_attempt":      updatedUser.ALAttempt,
		},
	})
}
