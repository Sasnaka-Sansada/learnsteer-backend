package admin

import (
	"crypto/subtle"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/auth"
	"gorm.io/gorm"
)

var serverStartedAt = time.Now()

type Handler struct {
	db *gorm.DB
}

func NewHandler(db *gorm.DB) *Handler {
	return &Handler{db: db}
}

func getAdminSecret() []byte {
	secret := strings.TrimSpace(os.Getenv("ADMIN_JWT_SECRET"))
	if secret == "" {
		secret = "learnsteer-platform-admin-separate-secret-2026"
	}
	return []byte(secret)
}

func getAdminCredentials() (string, string) {
	username := strings.TrimSpace(os.Getenv("ADMIN_USERNAME"))
	if username == "" {
		username = "admin"
	}
	password := strings.TrimSpace(os.Getenv("ADMIN_PASSWORD"))
	if password == "" {
		password = "LearnSteerAdmin@2026"
	}
	return username, password
}

func (h *Handler) RegisterRoutes(apiV1 *gin.RouterGroup) {
	adminGroup := apiV1.Group("/admin")
	{
		adminGroup.POST("/login", h.AdminLogin)

		protected := adminGroup.Group("")
		protected.Use(AdminAuthMiddleware())
		{
			protected.GET("/metrics", h.GetPlatformMetrics)
			protected.GET("/profile-pictures/pending", h.ListPendingProfilePictures)
			protected.POST("/profile-pictures/:userId/approve", h.ApproveProfilePicture)
			protected.POST("/profile-pictures/:userId/reject", h.RejectProfilePicture)
		}
	}
}

func AdminAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		authHeader := c.GetHeader("Authorization")
		if authHeader == "" || !strings.HasPrefix(authHeader, "Bearer ") {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"error":   "Admin authentication required",
			})
			return
		}

		tokenStr := strings.TrimPrefix(authHeader, "Bearer ")
		token, err := jwt.Parse(tokenStr, func(t *jwt.Token) (interface{}, error) {
			if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, jwt.ErrSignatureInvalid
			}
			return getAdminSecret(), nil
		})
		if err != nil || !token.Valid {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"error":   "Invalid or expired admin token",
			})
			return
		}

		claims, ok := token.Claims.(jwt.MapClaims)
		if !ok || claims["scope"] != "platform_admin" {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"success": false,
				"error":   "Admin privileges required",
			})
			return
		}

		c.Set("admin_username", claims["sub"])
		c.Next()
	}
}

type adminLoginRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

func (h *Handler) AdminLogin(c *gin.Context) {
	var req adminLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "Username and password are required",
		})
		return
	}

	expectedUser, expectedPass := getAdminCredentials()
	userMatch := subtle.ConstantTimeCompare([]byte(strings.TrimSpace(req.Username)), []byte(expectedUser)) == 1
	passMatch := subtle.ConstantTimeCompare([]byte(req.Password), []byte(expectedPass)) == 1
	if !userMatch || !passMatch {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"error":   "Invalid admin credentials",
		})
		return
	}

	now := time.Now()
	claims := jwt.MapClaims{
		"sub":   expectedUser,
		"scope": "platform_admin",
		"iat":   now.Unix(),
		"exp":   now.Add(12 * time.Hour).Unix(),
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(getAdminSecret())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"error":   "Failed to issue admin token",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"token":   signed,
		"admin": gin.H{
			"username": expectedUser,
			"role":     "platform_admin",
		},
	})
}

type countBreakdown struct {
	Label string `json:"label"`
	Count int64  `json:"count"`
}

func (h *Handler) GetPlatformMetrics(c *gin.Context) {
	now := time.Now()
	sevenDaysAgo := now.AddDate(0, 0, -7)
	startOfToday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())

	var totalUsers, newUsers7d, newUsersToday int64
	h.db.Model(&auth.User{}).Count(&totalUsers)
	h.db.Model(&auth.User{}).Where("created_at >= ?", sevenDaysAgo).Count(&newUsers7d)
	h.db.Model(&auth.User{}).Where("created_at >= ?", startOfToday).Count(&newUsersToday)

	var totalQuizzes, totalSubmissions, submissions7d int64
	h.db.Table("quizzes").Count(&totalQuizzes)
	h.db.Table("submissions").Count(&totalSubmissions)
	h.db.Table("submissions").Where("created_at >= ?", sevenDaysAgo).Count(&submissions7d)

	var activeLearners7d int64
	h.db.Table("submissions").
		Where("created_at >= ?", sevenDaysAgo).
		Select("COUNT(DISTINCT user_id)").
		Scan(&activeLearners7d)

	var avgScore float64
	h.db.Table("submissions").
		Select("COALESCE(AVG(score), 0)").
		Scan(&avgScore)

	var completedLessons int64
	h.db.Table("user_lesson_progress").
		Where("is_completed = ?", true).
		Count(&completedLessons)

	var pendingPictures int64
	h.db.Model(&auth.User{}).
		Where("picture_status = ? AND pending_picture <> ''", "pending").
		Count(&pendingPictures)

	var streamBreakdown []countBreakdown
	h.db.Model(&auth.User{}).
		Select("CASE WHEN COALESCE(TRIM(stream), '') = '' THEN 'Unspecified' ELSE stream END as label, COUNT(*) as count").
		Group("label").
		Order("count DESC").
		Limit(6).
		Scan(&streamBreakdown)

	var districtBreakdown []countBreakdown
	h.db.Model(&auth.User{}).
		Select("CASE WHEN COALESCE(TRIM(district), '') = '' THEN 'Unspecified' ELSE district END as label, COUNT(*) as count").
		Group("label").
		Order("count DESC").
		Limit(8).
		Scan(&districtBreakdown)

	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"usage": gin.H{
				"total_users":        totalUsers,
				"new_users_7d":       newUsers7d,
				"new_users_today":    newUsersToday,
				"active_learners_7d": activeLearners7d,
				"total_quizzes":      totalQuizzes,
				"total_submissions":  totalSubmissions,
				"submissions_7d":     submissions7d,
				"avg_quiz_score":     avgScore,
				"completed_lessons":  completedLessons,
				"pending_pictures":   pendingPictures,
			},
			"breakdowns": gin.H{
				"streams":   streamBreakdown,
				"districts": districtBreakdown,
			},
			"performance": gin.H{
				"uptime_seconds":  int64(time.Since(serverStartedAt).Seconds()),
				"goroutines":      runtime.NumGoroutine(),
				"memory_alloc_mb": float64(mem.Alloc) / (1024 * 1024),
				"memory_sys_mb":   float64(mem.Sys) / (1024 * 1024),
				"go_version":      runtime.Version(),
				"server_time":     now.Format(time.RFC3339),
			},
		},
	})
}

type pendingPictureDTO struct {
	UserID         uint      `json:"user_id"`
	StudentID      string    `json:"student_id"`
	FirstName      string    `json:"first_name"`
	LastName       string    `json:"last_name"`
	Nickname       string    `json:"nickname"`
	Email          string    `json:"email"`
	District       string    `json:"district"`
	Stream         string    `json:"stream"`
	CurrentPicture string    `json:"current_picture,omitempty"`
	PendingPicture string    `json:"pending_picture"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func (h *Handler) ListPendingProfilePictures(c *gin.Context) {
	var users []auth.User
	if err := h.db.Where("picture_status = ? AND pending_picture <> ''", "pending").
		Order("updated_at DESC").
		Find(&users).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"error":   "Failed to fetch pending profile pictures",
		})
		return
	}

	items := make([]pendingPictureDTO, 0, len(users))
	for _, u := range users {
		items = append(items, pendingPictureDTO{
			UserID:         u.ID,
			StudentID:      u.StudentID,
			FirstName:      u.FirstName,
			LastName:       u.LastName,
			Nickname:       u.Nickname,
			Email:          u.Email,
			District:       u.District,
			Stream:         u.Stream,
			CurrentPicture: u.Picture,
			PendingPicture: u.PendingPicture,
			UpdatedAt:      u.UpdatedAt,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    items,
	})
}

func (h *Handler) ApproveProfilePicture(c *gin.Context) {
	userID, err := strconv.ParseUint(c.Param("userId"), 10, 64)
	if err != nil || userID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid user ID"})
		return
	}

	var user auth.User
	if err := h.db.First(&user, uint(userID)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "User not found"})
		return
	}
	if strings.TrimSpace(user.PendingPicture) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "No pending profile picture to approve"})
		return
	}

	if err := h.db.Model(&user).Updates(map[string]interface{}{
		"picture":         user.PendingPicture,
		"pending_picture": "",
		"picture_status":  "approved",
	}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to approve profile picture"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Profile picture approved",
	})
}

func (h *Handler) RejectProfilePicture(c *gin.Context) {
	userID, err := strconv.ParseUint(c.Param("userId"), 10, 64)
	if err != nil || userID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid user ID"})
		return
	}

	var user auth.User
	if err := h.db.First(&user, uint(userID)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "User not found"})
		return
	}

	if err := h.db.Model(&user).Updates(map[string]interface{}{
		"pending_picture": "",
		"picture_status":  "rejected",
	}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to reject profile picture"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Profile picture rejected",
	})
}
