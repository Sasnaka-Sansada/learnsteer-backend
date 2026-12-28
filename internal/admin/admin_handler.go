package admin

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/auth"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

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

func getAdminSignupCode() string {
	code := strings.TrimSpace(os.Getenv("ADMIN_SIGNUP_CODE"))
	if code == "" {
		code = "LS-ADMIN-2026"
	}
	return code
}

func (h *Handler) RegisterRoutes(apiV1 *gin.RouterGroup) {
	// Public/student telemetry endpoint for feature demand tracking
	apiV1.POST("/telemetry/feature-event", h.RecordFeatureEvent)
	// Public signup count endpoint for the landing page hero pill
	apiV1.GET("/metrics/public", h.GetPublicMetrics)
	// Public landing-page banner slideshow endpoint (up to 5 configurable banners)
	apiV1.GET("/banners", h.GetPublicBanners)

	adminGroup := apiV1.Group("/admin")
	{
		adminGroup.POST("/login", h.AdminLogin)
		adminGroup.POST("/signup", h.AdminSignup)

		protected := adminGroup.Group("")
		protected.Use(AdminAuthMiddleware())
		{
			protected.GET("/me", h.GetAdminMe)
			protected.GET("/metrics", h.GetPlatformMetrics)
			protected.GET("/role-permissions", h.GetRolePermissions)
			protected.PUT("/role-permissions", h.UpdateRolePermissions)
			protected.GET("/banners", h.GetPublicBanners)
			protected.PUT("/banners", h.UpdateBanners)
			protected.GET("/users", h.requireFeature("students"), h.ListUsers)
			protected.GET("/users/:id", h.requireFeature("students"), h.GetUserDetail)
			protected.GET("/invite-codes", h.requireFeature("invite_codes"), h.ListInviteCodes)
			protected.POST("/invite-codes", h.requireFeature("invite_codes"), h.CreateInviteCode)
			protected.DELETE("/invite-codes/:id", h.requireFeature("invite_codes"), h.RevokeInviteCode)
			protected.GET("/profile-pictures/pending", h.requireFeature("photo_approvals"), h.ListPendingProfilePictures)
			protected.POST("/profile-pictures/:userId/approve", h.requireFeature("photo_approvals"), h.ApproveProfilePicture)
			protected.POST("/profile-pictures/:userId/reject", h.requireFeature("photo_approvals"), h.RejectProfilePicture)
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

		subStr, _ := claims["sub"].(string)
		roleStr, _ := claims["role"].(string)
		if strings.EqualFold(subStr, "admin") {
			roleStr = "super_admin"
		}
		if roleStr == "" {
			roleStr = "admin"
		}
		c.Set("admin_username", subStr)
		c.Set("admin_role", roleStr)
		c.Next()
	}
}

type adminLoginRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

var validAdminRoles = map[string]string{
	"super_admin":   "SADM",
	"admin":         "ADM",
	"developer":     "DEV",
	"data_analyst":  "DATA",
	"academic_team": "ACAD",
}

func normalizeAdminRole(raw string) (string, bool) {
	role := strings.ToLower(strings.TrimSpace(raw))
	_, ok := validAdminRoles[role]
	return role, ok
}

type adminSignupRequest struct {
	Username   string `json:"username" binding:"required"`
	FullName   string `json:"full_name" binding:"required"`
	Email      string `json:"email" binding:"required,email"`
	Password   string `json:"password" binding:"required,min=6"`
	Role       string `json:"role" binding:"required"`
	InviteCode string `json:"invite_code" binding:"required"`
}

func issueAdminToken(username, role string) (string, error) {
	if role == "" {
		role = "admin"
	}
	now := time.Now()
	claims := jwt.MapClaims{
		"sub":   username,
		"role":  role,
		"scope": "platform_admin",
		"iat":   now.Unix(),
		"exp":   now.Add(12 * time.Hour).Unix(),
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(getAdminSecret())
}

func (h *Handler) AdminSignup(c *gin.Context) {
	var req adminSignupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "Full name, username, valid email, password (min 6 chars), and invite code are required",
		})
		return
	}

	role, ok := normalizeAdminRole(req.Role)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "Invalid role. Allowed: super_admin, admin, developer, data_analyst, academic_team",
		})
		return
	}

	rawCode := strings.TrimSpace(req.InviteCode)
	var dbInvite AdminInviteCode
	usingDBInvite := false

	if err := h.db.Where("code = ?", rawCode).First(&dbInvite).Error; err == nil {
		if dbInvite.Revoked {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "error": "This invite code has been revoked"})
			return
		}
		if dbInvite.UsedAt != nil {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "error": "This invite code has already been used"})
			return
		}
		if time.Now().After(dbInvite.ExpiresAt) {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "error": "This invite code has expired"})
			return
		}
		if dbInvite.Role != "" && dbInvite.Role != role {
			c.JSON(http.StatusForbidden, gin.H{
				"success": false,
				"error":   fmt.Sprintf("This invite code is valid only for the %s role", strings.ReplaceAll(dbInvite.Role, "_", " ")),
			})
			return
		}
		usingDBInvite = true
	} else {
		expectedCode := getAdminSignupCode()
		if subtle.ConstantTimeCompare([]byte(rawCode), []byte(expectedCode)) != 1 {
			c.JSON(http.StatusForbidden, gin.H{
				"success": false,
				"error":   "Invalid admin invite code",
			})
			return
		}
	}

	username := strings.ToLower(strings.TrimSpace(req.Username))
	email := strings.ToLower(strings.TrimSpace(req.Email))
	fullName := strings.TrimSpace(req.FullName)

	var existing int64
	h.db.Model(&PlatformAdmin{}).Where("LOWER(username) = ? OR LOWER(email) = ?", username, email).Count(&existing)
	if existing > 0 {
		c.JSON(http.StatusConflict, gin.H{
			"success": false,
			"error":   "An admin account with that username or email already exists",
		})
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to hash password"})
		return
	}

	newAdmin := PlatformAdmin{
		Username:     username,
		FullName:     fullName,
		Email:        email,
		Role:         role,
		PasswordHash: string(hash),
	}
	if err := h.db.Create(&newAdmin).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to create admin account"})
		return
	}

	if usingDBInvite {
		now := time.Now()
		h.db.Model(&dbInvite).Updates(map[string]interface{}{
			"used_by": newAdmin.Username,
			"used_at": &now,
		})
	}

	signed, err := issueAdminToken(newAdmin.Username, newAdmin.Role)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to issue admin token"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"token":   signed,
		"admin": gin.H{
			"id":        newAdmin.ID,
			"username":  newAdmin.Username,
			"full_name": newAdmin.FullName,
			"email":     newAdmin.Email,
			"role":      newAdmin.Role,
		},
	})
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

	identifier := strings.TrimSpace(req.Username)

	// 1. Check DB-backed PlatformAdmin accounts (by username or email)
	var dbAdmin PlatformAdmin
	if err := h.db.Where("LOWER(username) = ? OR LOWER(email) = ?", strings.ToLower(identifier), strings.ToLower(identifier)).First(&dbAdmin).Error; err == nil {
		if bcrypt.CompareHashAndPassword([]byte(dbAdmin.PasswordHash), []byte(req.Password)) == nil {
			adminRole := dbAdmin.Role
			if strings.EqualFold(dbAdmin.Username, "admin") {
				adminRole = "super_admin"
			} else if adminRole == "" {
				adminRole = "admin"
			}
			signed, err := issueAdminToken(dbAdmin.Username, adminRole)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to issue admin token"})
				return
			}
			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"token":   signed,
				"admin": gin.H{
					"id":          dbAdmin.ID,
					"username":    dbAdmin.Username,
					"full_name":   dbAdmin.FullName,
					"email":       dbAdmin.Email,
					"role":        adminRole,
					"permissions": h.getFeaturesForRole(adminRole),
				},
			})
			return
		}
	}

	// 2. Fallback to env-configured bootstrap admin credentials
	expectedUser, expectedPass := getAdminCredentials()
	userMatch := subtle.ConstantTimeCompare([]byte(identifier), []byte(expectedUser)) == 1
	passMatch := subtle.ConstantTimeCompare([]byte(req.Password), []byte(expectedPass)) == 1
	if !userMatch || !passMatch {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"error":   "Invalid admin credentials",
		})
		return
	}

	signed, err := issueAdminToken(expectedUser, "super_admin")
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
			"username":    expectedUser,
			"role":        "super_admin",
			"permissions": h.getFeaturesForRole("super_admin"),
		},
	})
}

type featureEventRequest struct {
	FeatureKey   string `json:"feature_key" binding:"required"`
	FeatureTitle string `json:"feature_title"`
	EventType    string `json:"event_type" binding:"required"` // "view" | "vote"
	Route        string `json:"route"`
	UserID       uint   `json:"user_id"`
	Stream       string `json:"stream"`
	Medium       string `json:"medium"`
}

func (h *Handler) RecordFeatureEvent(c *gin.Context) {
	var req featureEventRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid telemetry payload"})
		return
	}

	key := strings.TrimSpace(req.FeatureKey)
	if key == "" || len(key) > 64 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "feature_key must be 1..64 characters"})
		return
	}
	eventType := strings.ToLower(strings.TrimSpace(req.EventType))
	if eventType != "view" && eventType != "vote" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "event_type must be 'view' or 'vote'"})
		return
	}

	ev := FeatureEvent{
		FeatureKey:   key,
		FeatureTitle: strings.TrimSpace(req.FeatureTitle),
		EventType:    eventType,
		Route:        strings.TrimSpace(req.Route),
		UserID:       req.UserID,
		Stream:       strings.TrimSpace(req.Stream),
		Medium:       strings.TrimSpace(req.Medium),
	}
	if err := h.db.Create(&ev).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to record feature event"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{"success": true})
}

type countBreakdown struct {
	Label string `json:"label"`
	Count int64  `json:"count"`
}

type funnelStep struct {
	Step       string  `json:"step"`
	Label      string  `json:"label"`
	Count      int64   `json:"count"`
	PctOfTotal float64 `json:"pct_of_total"`
	DropoffPct float64 `json:"dropoff_pct"`
}

type fieldCompletionStat struct {
	Field  string  `json:"field"`
	Label  string  `json:"label"`
	Filled int64   `json:"filled"`
	Pct    float64 `json:"pct"`
}

type featureDemandItem struct {
	Key           string `json:"key"`
	Title         string `json:"title"`
	Status        string `json:"status"`
	Views         int64  `json:"views"`
	Votes         int64  `json:"votes"`
	UniqueUsers   int64  `json:"unique_users"`
	SignalReason  string `json:"signal_reason"`
	PriorityScore int    `json:"priority_score"`
}

type dailySeriesPoint struct {
	Date        string `json:"date"`
	Signups     int64  `json:"signups"`
	Submissions int64  `json:"submissions"`
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func pctOf(part, whole int64) float64 {
	if whole <= 0 {
		return 0
	}
	return round1(float64(part) * 100 / float64(whole))
}

var colomboLoc = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Colombo")
	if err != nil {
		return time.FixedZone("Asia/Colombo", 5*3600+30*60)
	}
	return loc
}()

// PlatformBanner stores configurable landing-page slideshow banners (up to 5).
type PlatformBanner struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	SortOrder int       `gorm:"index" json:"sort_order"`
	ImageURL  string    `gorm:"type:text;not null" json:"image_url"`
	LinkURL   string    `gorm:"type:text" json:"link_url"`
	AltText   string    `gorm:"size:255" json:"alt_text"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (h *Handler) ensureBannerTable() {
	if h.db != nil {
		_ = h.db.AutoMigrate(&PlatformBanner{})
	}
}

// GetPublicBanners returns up to 5 active landing-page banners ordered by sort_order.
func (h *Handler) GetPublicBanners(c *gin.Context) {
	h.ensureBannerTable()
	var banners []PlatformBanner
	if h.db != nil {
		h.db.Order("sort_order ASC, id ASC").Limit(5).Find(&banners)
	}
	if banners == nil {
		banners = []PlatformBanner{}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    banners,
	})
}

// UpdateBanners replaces the landing-page slideshow banners (max 5).
func (h *Handler) UpdateBanners(c *gin.Context) {
	h.ensureBannerTable()
	var req struct {
		Banners []struct {
			ImageURL string `json:"image_url"`
			LinkURL  string `json:"link_url"`
			AltText  string `json:"alt_text"`
		} `json:"banners"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid banner payload"})
		return
	}
	if len(req.Banners) > 5 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "A maximum of 5 banners is allowed"})
		return
	}

	var toInsert []PlatformBanner
	for i, b := range req.Banners {
		img := strings.TrimSpace(b.ImageURL)
		if img == "" {
			continue
		}
		toInsert = append(toInsert, PlatformBanner{
			SortOrder: i,
			ImageURL:  img,
			LinkURL:   strings.TrimSpace(b.LinkURL),
			AltText:   strings.TrimSpace(b.AltText),
		})
	}

	err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("1 = 1").Delete(&PlatformBanner{}).Error; err != nil {
			return err
		}
		if len(toInsert) > 0 {
			if err := tx.Create(&toInsert).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to save banners"})
		return
	}
	if toInsert == nil {
		toInsert = []PlatformBanner{}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": toInsert})
}

// GetPublicMetrics returns only the public account-created count for the landing page.
func (h *Handler) GetPublicMetrics(c *gin.Context) {
	var totalUsers int64
	if h.db != nil {
		h.db.Model(&auth.User{}).Count(&totalUsers)
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"step":  "signed_up",
			"label": "Account Created",
			"count": totalUsers,
		},
	})
}

// ListUsers returns recently signed-up students with basic progress summary.
func (h *Handler) ListUsers(c *gin.Context) {
	search := strings.TrimSpace(strings.ToLower(c.Query("search")))
	limit := 50
	if raw := c.Query("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}

	offset := 0
	if raw := c.Query("offset"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 && n <= 100000 {
			offset = n
		}
	}

	query := h.db.Model(&auth.User{}).Order("created_at DESC, id DESC").Limit(limit).Offset(offset)
	if search != "" {
		like := "%" + escapeLike(search) + "%"
		query = query.Where(
			`LOWER(first_name) LIKE ? ESCAPE '\' OR LOWER(last_name) LIKE ? ESCAPE '\' OR LOWER(email) LIKE ? ESCAPE '\' OR LOWER(student_id) LIKE ? ESCAPE '\' OR LOWER(district) LIKE ? ESCAPE '\' OR LOWER(stream) LIKE ? ESCAPE '\'`,
			like, like, like, like, like, like,
		)
	}

	var users []auth.User
	if err := query.Find(&users).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to load users"})
		return
	}

	userIDs := make([]uint, 0, len(users))
	for _, u := range users {
		userIDs = append(userIDs, u.ID)
	}

	type quizStat struct {
		UserID uint
		Count  int64
		Avg    float64
	}
	quizStatsMap := make(map[uint]quizStat, len(userIDs))
	lessonCountMap := make(map[uint]int64, len(userIDs))

	if len(userIDs) > 0 {
		var qStats []quizStat
		if err := h.db.Table("submissions").
			Select("user_id, COUNT(*) as count, COALESCE(AVG(score), 0) as avg").
			Where("user_id IN ?", userIDs).
			Group("user_id").
			Scan(&qStats).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to load users"})
			return
		}
		for _, s := range qStats {
			quizStatsMap[s.UserID] = s
		}

		type lessonStat struct {
			UserID uint
			Count  int64
		}
		var lStats []lessonStat
		if err := h.db.Table("user_lesson_progress").
			Select("user_id, COUNT(*) as count").
			Where("user_id IN ? AND is_completed = ?", userIDs, true).
			Group("user_id").
			Scan(&lStats).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to load users"})
			return
		}
		for _, s := range lStats {
			lessonCountMap[s.UserID] = s.Count
		}
	}

	rows := make([]gin.H, 0, len(users))
	for _, u := range users {
		qs := quizStatsMap[u.ID]
		rows = append(rows, gin.H{
			"id":                u.ID,
			"student_id":        u.StudentID,
			"nickname":          u.Nickname,
			"first_name":        u.FirstName,
			"last_name":         u.LastName,
			"email":             u.Email,
			"stream":            u.Stream,
			"medium":            u.Medium,
			"district":          u.District,
			"al_year":           u.ALYear,
			"picture":           u.Picture,
			"day_streak":        u.DayStreak,
			"xp":                u.XP,
			"island_rank":       u.IslandRank,
			"created_at":        u.CreatedAt,
			"quiz_count":        qs.Count,
			"avg_score":         round1(qs.Avg),
			"completed_lessons": lessonCountMap[u.ID],
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    rows,
	})
}

// escapeLike makes \, % and _ match literally in a LIKE pattern that uses ESCAPE '\'.
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "%", `\%`)
	return strings.ReplaceAll(s, "_", `\_`)
}

// studentProfileView is the allow-list of student fields an admin may see.
// National ID, phone numbers, date of birth, gender and Google ID are left out on purpose.
func studentProfileView(u auth.User) gin.H {
	return gin.H{
		"id":             u.ID,
		"student_id":     u.StudentID,
		"nickname":       u.Nickname,
		"first_name":     u.FirstName,
		"last_name":      u.LastName,
		"email":          u.Email,
		"stream":         u.Stream,
		"medium":         u.Medium,
		"al_year":        u.ALYear,
		"al_attempt":     u.ALAttempt,
		"district":       u.District,
		"school":         u.School,
		"city":           u.City,
		"picture":        u.Picture,
		"picture_status": u.PictureStatus,
		"day_streak":     u.DayStreak,
		"xp":             u.XP,
		"island_rank":    u.IslandRank,
		"created_at":     u.CreatedAt,
		"last_active_at": u.LastActiveAt,
	}
}

// GetUserDetail returns a single student's profile (allow-listed fields) and progress.
func (h *Handler) GetUserDetail(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid user ID"})
		return
	}

	var u auth.User
	if err := h.db.First(&u, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "User not found"})
		return
	}

	type subRow struct {
		ID        uint      `json:"id"`
		QuizID    uint      `json:"quiz_id"`
		Score     int       `json:"score"`
		CreatedAt time.Time `json:"created_at"`
	}
	var recentSubs []subRow
	h.db.Table("submissions").
		Select("id, quiz_id, score, created_at").
		Where("user_id = ?", u.ID).
		Order("created_at DESC").
		Limit(20).
		Scan(&recentSubs)

	var totalSubs int64
	var avgScore float64
	h.db.Table("submissions").Where("user_id = ?", u.ID).Count(&totalSubs)
	h.db.Table("submissions").Select("COALESCE(AVG(score), 0)").Where("user_id = ?", u.ID).Scan(&avgScore)

	var completedLessons int64
	h.db.Table("user_lesson_progress").Where("user_id = ? AND is_completed = ?", u.ID, true).Count(&completedLessons)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"profile": studentProfileView(u),
			"progress": gin.H{
				"total_submissions":  totalSubs,
				"avg_score":          round1(avgScore),
				"completed_lessons":  completedLessons,
				"day_streak":         u.DayStreak,
				"xp":                 u.XP,
				"island_rank":        u.IslandRank,
				"recent_submissions": recentSubs,
			},
		},
	})
}

func (h *Handler) GetPlatformMetrics(c *gin.Context) {
	now := time.Now().In(colomboLoc)
	fifteenMinAgo := now.Add(-15 * time.Minute)
	sevenDaysAgo := now.AddDate(0, 0, -7)
	thirtyDaysAgo := now.AddDate(0, 0, -30)
	fourteenDaysAgo := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, colomboLoc).AddDate(0, 0, -13)
	startOfToday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, colomboLoc)

	// Load users for accurate dialect-safe onboarding & cohort calculations
	var users []auth.User
	h.db.Order("created_at ASC").Find(&users)
	totalUsers := int64(len(users))

	var newUsersToday, newUsers7d, newUsers30d int64
	var googleUsers, passwordUsers int64
	var contactVerifiedCount, enrichedCount int64
	var hasStream, hasMedium, hasDistrict, hasSchool, hasALYear, hasALAttempt, hasRealPhone, hasGender, hasDOB, hasPicture int64

	userMap := make(map[uint]auth.User, len(users))
	signupDates := make(map[string]int64, 14)

	for _, u := range users {
		userMap[u.ID] = u
		if !u.CreatedAt.Before(startOfToday) {
			newUsersToday++
		}
		if !u.CreatedAt.Before(sevenDaysAgo) {
			newUsers7d++
		}
		if !u.CreatedAt.Before(thirtyDaysAgo) {
			newUsers30d++
		}
		if !u.CreatedAt.Before(fourteenDaysAgo) {
			dayKey := u.CreatedAt.In(colomboLoc).Format("2006-01-02")
			signupDates[dayKey]++
		}

		isGoogle := strings.TrimSpace(u.GoogleID) != "" || u.PasswordHash == "OAUTH_GOOGLE"
		if isGoogle {
			googleUsers++
		} else {
			passwordUsers++
		}

		realPhone := strings.TrimSpace(u.WhatsappNumber) != "" && strings.TrimSpace(u.WhatsappNumber) != "0700000000"
		if realPhone || isGoogle {
			contactVerifiedCount++
		}

		if strings.TrimSpace(u.Stream) != "" && u.Stream != "N/A" {
			hasStream++
		}
		if strings.TrimSpace(u.Medium) != "" && u.Medium != "N/A" {
			hasMedium++
		}
		if strings.TrimSpace(u.District) != "" {
			hasDistrict++
		}
		if strings.TrimSpace(u.School) != "" {
			hasSchool++
		}
		if strings.TrimSpace(u.ALYear) != "" {
			hasALYear++
		}
		if strings.TrimSpace(u.ALAttempt) != "" {
			hasALAttempt++
		}
		if realPhone || (strings.TrimSpace(u.Phone) != "" && strings.TrimSpace(u.Phone) != "0700000000") {
			hasRealPhone++
		}
		if strings.TrimSpace(u.Gender) != "" {
			hasGender++
		}
		if strings.TrimSpace(u.DateOfBirth) != "" {
			hasDOB++
		}
		if strings.TrimSpace(u.Picture) != "" || strings.TrimSpace(u.PendingPicture) != "" {
			hasPicture++
		}
		if strings.TrimSpace(u.District) != "" && strings.TrimSpace(u.School) != "" && strings.TrimSpace(u.ALYear) != "" {
			enrichedCount++
		}
	}

	// Submissions & Lesson Progress for activation, retention, TTFQ, and DS distributions
	type subSummary struct {
		ID          uint
		UserID      uint
		QuizID      uint
		Score       int
		CreatedAt   time.Time
		StartedAt   time.Time
		CompletedAt *time.Time
	}
	var subs []subSummary
	h.db.Table("submissions").
		Select("id, user_id, quiz_id, score, created_at, started_at, completed_at").
		Order("created_at ASC").
		Scan(&subs)

	type lessonProgSummary struct {
		UserID        uint
		IsCompleted   bool
		LastWatchedAt time.Time
	}
	var lessonProgs []lessonProgSummary
	h.db.Table("user_lesson_progress").
		Select("user_id, is_completed, last_watched_at").
		Scan(&lessonProgs)

	var totalQuizzes int64
	h.db.Table("quizzes").Count(&totalQuizzes)

	var totalAnswers, correctAnswers int64
	h.db.Table("answers").Count(&totalAnswers)
	h.db.Table("answers").Where("is_correct = ?", true).Count(&correctAnswers)

	var qaTotal, qaUnanswered int64
	h.db.Table("lesson_qa").Count(&qaTotal)
	h.db.Table("lesson_qa").Where("is_answered = ?", false).Count(&qaUnanswered)

	var pendingPictures int64
	h.db.Model(&auth.User{}).Where("picture_status = ? AND pending_picture <> ''", "pending").Count(&pendingPictures)

	// Per-user activity maps
	firstSubAt := make(map[uint]time.Time)
	subCountByUser := make(map[uint]int)
	activeDaysByUser := make(map[uint]map[string]struct{})
	activeNowSet := make(map[uint]struct{})
	activeTodaySet := make(map[uint]struct{})
	active7dSet := make(map[uint]struct{})
	active30dSet := make(map[uint]struct{})
	userQuizPair := make(map[string]int)

	subDates := make(map[string]int64, 14)
	scoreBuckets := [5]int64{} // 0-20, 21-40, 41-60, 61-80, 81-100+
	hourBuckets := [6]int64{}  // 00-04, 04-08, 08-12, 12-16, 16-20, 20-24

	var submissions7d int64
	var scoreSum int64
	var durationSumMin float64
	var durationCount int64
	var retakeCount int64

	recordActiveDay := func(uid uint, ts time.Time) {
		if uid == 0 || ts.IsZero() {
			return
		}
		ts = ts.In(colomboLoc)
		if _, ok := activeDaysByUser[uid]; !ok {
			activeDaysByUser[uid] = make(map[string]struct{})
		}
		activeDaysByUser[uid][ts.Format("2006-01-02")] = struct{}{}
		if !ts.Before(fifteenMinAgo) {
			activeNowSet[uid] = struct{}{}
		}
		if !ts.Before(startOfToday) {
			activeTodaySet[uid] = struct{}{}
		}
		if !ts.Before(sevenDaysAgo) {
			active7dSet[uid] = struct{}{}
		}
		if !ts.Before(thirtyDaysAgo) {
			active30dSet[uid] = struct{}{}
		}
		hourBuckets[(ts.Hour()/4)%6]++
	}

	for _, u := range users {
		if u.LastActiveAt != nil && !u.LastActiveAt.IsZero() {
			recordActiveDay(u.ID, *u.LastActiveAt)
		}
	}

	for _, s := range subs {
		subCountByUser[s.UserID]++
		scoreSum += int64(s.Score)
		if prev, exists := firstSubAt[s.UserID]; !exists || s.CreatedAt.Before(prev) {
			firstSubAt[s.UserID] = s.CreatedAt
		}
		if !s.CreatedAt.Before(sevenDaysAgo) {
			submissions7d++
		}
		if !s.CreatedAt.Before(fourteenDaysAgo) {
			subDates[s.CreatedAt.Format("2006-01-02")]++
		}
		recordActiveDay(s.UserID, s.CreatedAt)

		pairKey := fmt.Sprintf("%d:%d", s.UserID, s.QuizID)
		userQuizPair[pairKey]++
		if userQuizPair[pairKey] > 1 {
			retakeCount++
		}

		if s.CompletedAt != nil && !s.StartedAt.IsZero() && s.CompletedAt.After(s.StartedAt) {
			mins := s.CompletedAt.Sub(s.StartedAt).Minutes()
			if mins > 0 && mins <= 360 {
				durationSumMin += mins
				durationCount++
			}
		}

		switch {
		case s.Score <= 20:
			scoreBuckets[0]++
		case s.Score <= 40:
			scoreBuckets[1]++
		case s.Score <= 60:
			scoreBuckets[2]++
		case s.Score <= 80:
			scoreBuckets[3]++
		default:
			scoreBuckets[4]++
		}
	}

	var completedLessons int64
	lessonUserSet := make(map[uint]struct{})
	for _, lp := range lessonProgs {
		if lp.IsCompleted {
			completedLessons++
		}
		if lp.UserID != 0 {
			lessonUserSet[lp.UserID] = struct{}{}
		}
		recordActiveDay(lp.UserID, lp.LastWatchedAt)
	}

	var activatedUsers, retainedUsers int64
	ttfqMinsList := make([]float64, 0, len(firstSubAt))
	var ttfqWithin24h int64

	for _, u := range users {
		subCnt := subCountByUser[u.ID]
		_, hasLesson := lessonUserSet[u.ID]
		if subCnt > 0 || hasLesson {
			activatedUsers++
		}
		if subCnt >= 2 || len(activeDaysByUser[u.ID]) >= 2 {
			retainedUsers++
		}
		if firstSub, ok := firstSubAt[u.ID]; ok && !firstSub.Before(u.CreatedAt) {
			mins := firstSub.Sub(u.CreatedAt).Minutes()
			ttfqMinsList = append(ttfqMinsList, mins)
			if mins <= 24*60 {
				ttfqWithin24h++
			}
		}
	}

	avgTTFQ := 0.0
	medianTTFQ := 0.0
	if len(ttfqMinsList) > 0 {
		sort.Float64s(ttfqMinsList)
		sum := 0.0
		for _, v := range ttfqMinsList {
			sum += v
		}
		avgTTFQ = round1(sum / float64(len(ttfqMinsList)))
		mid := len(ttfqMinsList) / 2
		if len(ttfqMinsList)%2 == 0 {
			medianTTFQ = round1((ttfqMinsList[mid-1] + ttfqMinsList[mid]) / 2)
		} else {
			medianTTFQ = round1(ttfqMinsList[mid])
		}
	}

	// Build 5-step onboarding funnel with step drop-off
	rawSteps := []struct {
		step  string
		label string
		count int64
	}{
		{"signed_up", "Account Created", totalUsers},
		{"contact_verified", "Contact / OAuth Verified", contactVerifiedCount},
		{"profile_enriched", "Academic Profile Enriched", enrichedCount},
		{"activated_first_action", "First Quiz or Lesson", activatedUsers},
		{"retained_multi_session", "Multi-Session Retained", retainedUsers},
	}
	funnel := make([]funnelStep, len(rawSteps))
	for i, st := range rawSteps {
		dropoff := 0.0
		if i > 0 && rawSteps[i-1].count > 0 {
			diff := rawSteps[i-1].count - st.count
			if diff > 0 {
				dropoff = round1(float64(diff) * 100 / float64(rawSteps[i-1].count))
			}
		}
		funnel[i] = funnelStep{
			Step:       st.step,
			Label:      st.label,
			Count:      st.count,
			PctOfTotal: pctOf(st.count, totalUsers),
			DropoffPct: dropoff,
		}
	}

	fieldCompletion := []fieldCompletionStat{
		{Field: "stream", Label: "A/L Stream", Filled: hasStream, Pct: pctOf(hasStream, totalUsers)},
		{Field: "medium", Label: "Study Medium", Filled: hasMedium, Pct: pctOf(hasMedium, totalUsers)},
		{Field: "phone", Label: "Phone / WhatsApp", Filled: hasRealPhone, Pct: pctOf(hasRealPhone, totalUsers)},
		{Field: "district", Label: "District", Filled: hasDistrict, Pct: pctOf(hasDistrict, totalUsers)},
		{Field: "school", Label: "School", Filled: hasSchool, Pct: pctOf(hasSchool, totalUsers)},
		{Field: "al_year", Label: "A/L Batch Year", Filled: hasALYear, Pct: pctOf(hasALYear, totalUsers)},
		{Field: "al_attempt", Label: "Attempt Number", Filled: hasALAttempt, Pct: pctOf(hasALAttempt, totalUsers)},
		{Field: "gender", Label: "Gender", Filled: hasGender, Pct: pctOf(hasGender, totalUsers)},
		{Field: "date_of_birth", Label: "Date of Birth", Filled: hasDOB, Pct: pctOf(hasDOB, totalUsers)},
		{Field: "profile_picture", Label: "Profile Photo", Filled: hasPicture, Pct: pctOf(hasPicture, totalUsers)},
	}

	// Device split from user_sessions
	var userAgents []string
	h.db.Table("user_sessions").Select("user_agent").Scan(&userAgents)
	var mobileSessions, desktopSessions int64
	for _, ua := range userAgents {
		low := strings.ToLower(ua)
		if strings.Contains(low, "mobile") || strings.Contains(low, "iphone") || strings.Contains(low, "android") || strings.Contains(low, "ipad") {
			mobileSessions++
		} else if strings.TrimSpace(ua) != "" {
			desktopSessions++
		}
	}
	totalDeviceSessions := mobileSessions + desktopSessions

	// Feature demand telemetry aggregation
	var events []FeatureEvent
	h.db.Find(&events)
	type featAgg struct {
		title string
		views int64
		votes int64
		users map[uint]struct{}
	}
	aggByKey := make(map[string]*featAgg)
	for _, ev := range events {
		agg, ok := aggByKey[ev.FeatureKey]
		if !ok {
			agg = &featAgg{title: ev.FeatureTitle, users: make(map[uint]struct{})}
			aggByKey[ev.FeatureKey] = agg
		}
		if agg.title == "" && ev.FeatureTitle != "" {
			agg.title = ev.FeatureTitle
		}
		if ev.EventType == "vote" {
			agg.votes++
		} else {
			agg.views++
		}
		if ev.UserID != 0 {
			agg.users[ev.UserID] = struct{}{}
		}
	}

	overallMCQAccuracy := pctOf(correctAnswers, totalAnswers)
	totalSubmissions := int64(len(subs))
	retakeRate := pctOf(retakeCount, totalSubmissions)
	unansweredQAPct := pctOf(qaUnanswered, qaTotal)
	mobilePct := pctOf(mobileSessions, totalDeviceSessions)
	avgQuizDuration := 0.0
	if durationCount > 0 {
		avgQuizDuration = round1(durationSumMin / float64(durationCount))
	}
	avgScore := 0.0
	if totalSubmissions > 0 {
		avgScore = round1(float64(scoreSum) / float64(totalSubmissions))
	}

	candidates := []struct {
		key    string
		title  string
		status string
		bonus  int
		reason string
	}{
		{
			key:    "subjects_syllabus",
			title:  "Subjects & Video Syllabus",
			status: "Coming Soon",
			bonus:  boolBonus(completedLessons == 0 && totalUsers > 0, 20),
			reason: "Core syllabus hub page traffic + video lesson demand",
		},
		{
			key:    "revision_modules",
			title:  "Smart Revision & Flashcards",
			status: "Coming Soon",
			bonus:  boolBonus(overallMCQAccuracy > 0 && overallMCQAccuracy < 65, 30) + boolBonus(retakeRate >= 15, 15),
			reason: fmt.Sprintf("MCQ accuracy at %.1f%% with %.1f%% retake rate signals revision need", overallMCQAccuracy, retakeRate),
		},
		{
			key:    "past_papers",
			title:  "Past Papers & Marking Schemes",
			status: "Coming Soon",
			bonus:  boolBonus(totalSubmissions >= 5, 22),
			reason: "Students practicing MCQs need full national past paper archives",
		},
		{
			key:    "qa_forum",
			title:  "Instructor Q&A & Peer Forum",
			status: "Partial",
			bonus:  boolBonus(qaUnanswered > 0, 25),
			reason: fmt.Sprintf("%d unanswered lesson Q&A questions detected", qaUnanswered),
		},
		{
			key:    "mobile_pwa",
			title:  "Mobile-First & Offline Quiz Mode",
			status: "Planned",
			bonus:  boolBonus(mobilePct >= 60, 28),
			reason: fmt.Sprintf("%.1f%% of student sessions originate from mobile devices", mobilePct),
		},
	}

	featureDemand := make([]featureDemandItem, 0, len(candidates)+len(aggByKey))
	seenKeys := make(map[string]struct{})
	for _, cand := range candidates {
		seenKeys[cand.key] = struct{}{}
		agg := aggByKey[cand.key]
		var views, votes, uniq int64
		if agg != nil {
			views = agg.views
			votes = agg.votes
			uniq = int64(len(agg.users))
		}
		score := int(votes*10+views*2) + cand.bonus
		featureDemand = append(featureDemand, featureDemandItem{
			Key:           cand.key,
			Title:         cand.title,
			Status:        cand.status,
			Views:         views,
			Votes:         votes,
			UniqueUsers:   uniq,
			SignalReason:  cand.reason,
			PriorityScore: score,
		})
	}
	for k, agg := range aggByKey {
		if _, ok := seenKeys[k]; ok {
			continue
		}
		title := agg.title
		if title == "" {
			title = k
		}
		featureDemand = append(featureDemand, featureDemandItem{
			Key:           k,
			Title:         title,
			Status:        "Tracked",
			Views:         agg.views,
			Votes:         agg.votes,
			UniqueUsers:   int64(len(agg.users)),
			SignalReason:  "Direct student visits and priority votes",
			PriorityScore: int(agg.votes*10 + agg.views*2),
		})
	}
	sort.Slice(featureDemand, func(i, j int) bool {
		if featureDemand[i].PriorityScore != featureDemand[j].PriorityScore {
			return featureDemand[i].PriorityScore > featureDemand[j].PriorityScore
		}
		return featureDemand[i].Votes > featureDemand[j].Votes
	})

	var recommendedNext *featureDemandItem
	if len(featureDemand) > 0 {
		top := featureDemand[0]
		recommendedNext = &top
	}

	// Build 14-day daily series
	dailySeries := make([]dailySeriesPoint, 0, 14)
	for i := 0; i < 14; i++ {
		d := fourteenDaysAgo.AddDate(0, 0, i).Format("2006-01-02")
		dailySeries = append(dailySeries, dailySeriesPoint{
			Date:        d,
			Signups:     signupDates[d],
			Submissions: subDates[d],
		})
	}

	// Breakdowns
	var streamBreakdown, districtBreakdown, mediumBreakdown, alYearBreakdown, attemptBreakdown []countBreakdown
	h.db.Model(&auth.User{}).
		Select("CASE WHEN COALESCE(TRIM(stream), '') = '' THEN 'Unspecified' ELSE stream END as label, COUNT(*) as count").
		Group("label").Order("count DESC").Limit(8).Scan(&streamBreakdown)
	h.db.Model(&auth.User{}).
    	Select("TRIM(district) AS label, COUNT(*) AS count").
		Where("district IS NOT NULL AND TRIM(district) <> ''").
		Group("TRIM(district)").
		Order("count DESC").
		Scan(&districtBreakdown)
	h.db.Model(&auth.User{}).
		Select("CASE WHEN COALESCE(TRIM(medium), '') = '' THEN 'Unspecified' ELSE medium END as label, COUNT(*) as count").
		Group("label").Order("count DESC").Scan(&mediumBreakdown)
	h.db.Model(&auth.User{}).
		Select("CASE WHEN COALESCE(TRIM(al_year), '') = '' THEN 'Unspecified' ELSE al_year END as label, COUNT(*) as count").
		Group("label").Order("count DESC").Limit(6).Scan(&alYearBreakdown)
	h.db.Model(&auth.User{}).
		Select("CASE WHEN COALESCE(TRIM(al_attempt), '') = '' THEN 'Unspecified' ELSE al_attempt END as label, COUNT(*) as count").
		Group("label").Order("count DESC").Scan(&attemptBreakdown)

	dauToday := int64(len(activeTodaySet))
	mau30d := int64(len(active30dSet))
	stickiness := pctOf(dauToday, mau30d)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"usage": gin.H{
				"total_users":            totalUsers,
				"new_users_today":        newUsersToday,
				"new_users_7d":           newUsers7d,
				"new_users_30d":          newUsers30d,
				"active_now":             int64(len(activeNowSet)),
				"active_window_min":      15,
				"timezone":               "Asia/Colombo",
				"dau_today":              dauToday,
				"active_learners_7d":     int64(len(active7dSet)),
				"active_learners_30d":    mau30d,
				"stickiness_dau_mau_pct": stickiness,
				"total_quizzes":          totalQuizzes,
				"total_submissions":      totalSubmissions,
				"submissions_7d":         submissions7d,
				"avg_quiz_score":         avgScore,
				"completed_lessons":      completedLessons,
				"lesson_qa_total":        qaTotal,
				"lesson_qa_unanswered":   qaUnanswered,
				"pending_pictures":       pendingPictures,
			},
			"onboarding": gin.H{
				"funnel": funnel,
				"auth_methods": gin.H{
					"google":   googleUsers,
					"password": passwordUsers,
				},
				"ttfq": gin.H{
					"avg_minutes":              avgTTFQ,
					"median_minutes":           medianTTFQ,
					"converted_within_24h_pct": pctOf(ttfqWithin24h, int64(len(ttfqMinsList))),
					"total_converted_users":    len(ttfqMinsList),
				},
				"field_completion": fieldCompletion,
			},
			"next_feature_signals": gin.H{
				"recommended_next": recommendedNext,
				"feature_demand":   featureDemand,
				"learning_signals": gin.H{
					"overall_mcq_accuracy_pct": overallMCQAccuracy,
					"quiz_retake_rate_pct":     retakeRate,
					"avg_quiz_duration_min":    avgQuizDuration,
					"unanswered_qa_pct":        unansweredQAPct,
					"mobile_traffic_pct":       mobilePct,
					"desktop_traffic_pct":      pctOf(desktopSessions, totalDeviceSessions),
				},
			},
			"data_science": gin.H{
				"daily_series_14d": dailySeries,
				"score_distribution": []countBreakdown{
					{Label: "0-20", Count: scoreBuckets[0]},
					{Label: "21-40", Count: scoreBuckets[1]},
					{Label: "41-60", Count: scoreBuckets[2]},
					{Label: "61-80", Count: scoreBuckets[3]},
					{Label: "81-100+", Count: scoreBuckets[4]},
				},
				"study_hour_buckets": []countBreakdown{
					{Label: "00-04", Count: hourBuckets[0]},
					{Label: "04-08", Count: hourBuckets[1]},
					{Label: "08-12", Count: hourBuckets[2]},
					{Label: "12-16", Count: hourBuckets[3]},
					{Label: "16-20", Count: hourBuckets[4]},
					{Label: "20-24", Count: hourBuckets[5]},
				},
			},
			"breakdowns": gin.H{
				"streams":     streamBreakdown,
				"districts":   districtBreakdown,
				"mediums":     mediumBreakdown,
				"al_years":    alYearBreakdown,
				"al_attempts": attemptBreakdown,
				"devices": []countBreakdown{
					{Label: "Mobile", Count: mobileSessions},
					{Label: "Desktop", Count: desktopSessions},
				},
			},
		},
	})
}

func boolBonus(cond bool, pts int) int {
	if cond {
		return pts
	}
	return 0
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

type createInviteCodeRequest struct {
	Role           string `json:"role"`
	Note           string `json:"note"`
	ExpiresInHours int    `json:"expires_in_hours"`
}

type inviteCodeDTO struct {
	ID        uint       `json:"id"`
	Code      string     `json:"code"`
	Role      string     `json:"role"`
	CreatedBy string     `json:"created_by"`
	Note      string     `json:"note"`
	Status    string     `json:"status"` // active | used | expired | revoked
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	UsedBy    string     `json:"used_by,omitempty"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
}

func computeInviteStatus(inv AdminInviteCode) string {
	if inv.Revoked {
		return "revoked"
	}
	if inv.UsedAt != nil {
		return "used"
	}
	if time.Now().After(inv.ExpiresAt) {
		return "expired"
	}
	return "active"
}

func generateRandomInviteCode(role string) (string, error) {
	prefix, ok := validAdminRoles[role]
	if !ok {
		prefix = "ADM"
	}
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	hexStr := strings.ToUpper(hex.EncodeToString(b))
	return fmt.Sprintf("LS-%s-%s-%s", prefix, hexStr[:4], hexStr[4:]), nil
}

func (h *Handler) ListInviteCodes(c *gin.Context) {
	var codes []AdminInviteCode
	if err := h.db.Order("created_at DESC").Limit(100).Find(&codes).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to fetch invite codes"})
		return
	}

	items := make([]inviteCodeDTO, 0, len(codes))
	for _, inv := range codes {
		r := inv.Role
		if r == "" {
			r = "admin"
		}
		items = append(items, inviteCodeDTO{
			ID:        inv.ID,
			Code:      inv.Code,
			Role:      r,
			CreatedBy: inv.CreatedBy,
			Note:      inv.Note,
			Status:    computeInviteStatus(inv),
			CreatedAt: inv.CreatedAt,
			ExpiresAt: inv.ExpiresAt,
			UsedBy:    inv.UsedBy,
			UsedAt:    inv.UsedAt,
		})
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": items})
}

func (h *Handler) CreateInviteCode(c *gin.Context) {
	var req createInviteCodeRequest
	_ = c.ShouldBindJSON(&req)

	role := "admin"
	if strings.TrimSpace(req.Role) != "" {
		normalized, ok := normalizeAdminRole(req.Role)
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false,
				"error":   "Invalid role. Allowed: super_admin, admin, developer, data_analyst, academic_team",
			})
			return
		}
		role = normalized
	}

	hours := req.ExpiresInHours
	if hours <= 0 {
		hours = 24
	}
	if hours > 168 {
		hours = 168
	}

	codeStr, err := generateRandomInviteCode(role)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to generate invite code"})
		return
	}

	createdBy := "admin"
	if v, ok := c.Get("admin_username"); ok {
		if s, ok := v.(string); ok && s != "" {
			createdBy = s
		}
	}

	inv := AdminInviteCode{
		Code:      codeStr,
		Role:      role,
		CreatedBy: createdBy,
		Note:      strings.TrimSpace(req.Note),
		ExpiresAt: time.Now().Add(time.Duration(hours) * time.Hour),
	}
	if err := h.db.Create(&inv).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to save invite code"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"data": inviteCodeDTO{
			ID:        inv.ID,
			Code:      inv.Code,
			Role:      inv.Role,
			CreatedBy: inv.CreatedBy,
			Note:      inv.Note,
			Status:    "active",
			CreatedAt: inv.CreatedAt,
			ExpiresAt: inv.ExpiresAt,
		},
	})
}

func (h *Handler) RevokeInviteCode(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid invite code ID"})
		return
	}

	var inv AdminInviteCode
	if err := h.db.First(&inv, uint(id)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Invite code not found"})
		return
	}
	if inv.UsedAt != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Cannot revoke an already used invite code"})
		return
	}

	if err := h.db.Model(&inv).Update("revoked", true).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to revoke invite code"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "message": "Invite code revoked"})
}

var allAdminFeatures = []string{
	"overview",
	"onboarding",
	"next_feature",
	"data_analysis",
	"photo_approvals",
	"invite_codes",
	"students",
}

// "students" (student records) is granted to super_admin only by default.
// Other roles get it only when a super admin ticks it in the permissions screen.
var defaultRoleFeatures = map[string][]string{
	"super_admin":   {"overview", "onboarding", "next_feature", "data_analysis", "photo_approvals", "invite_codes", "students"},
	"admin":         {"overview", "onboarding", "next_feature", "photo_approvals", "invite_codes"},
	"developer":     {"overview", "onboarding", "next_feature", "data_analysis"},
	"data_analyst":  {"overview", "onboarding", "next_feature", "data_analysis"},
	"academic_team": {"overview", "next_feature", "photo_approvals"},
}

func (h *Handler) getFeaturesForRole(role string) []string {
	if role == "super_admin" {
		out := make([]string, len(allAdminFeatures))
		copy(out, allAdminFeatures)
		return out
	}
	var rec AdminRolePermission
	if err := h.db.Where("role = ?", role).First(&rec).Error; err == nil && rec.FeaturesJSON != "" {
		var parsed []string
		if json.Unmarshal([]byte(rec.FeaturesJSON), &parsed) == nil {
			return parsed
		}
	}
	if def, ok := defaultRoleFeatures[role]; ok {
		out := make([]string, len(def))
		copy(out, def)
		return out
	}
	return []string{"overview"}
}

func (h *Handler) requireFeature(feature string) gin.HandlerFunc {
	return func(c *gin.Context) {
		role, _ := c.Get("admin_role")
		roleStr, _ := role.(string)
		if roleStr == "super_admin" {
			c.Next()
			return
		}
		for _, f := range h.getFeaturesForRole(roleStr) {
			if f == feature {
				c.Next()
				return
			}
		}
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
			"success": false,
			"error":   fmt.Sprintf("Your role (%s) does not have access to %s", roleStr, feature),
		})
	}
}

func (h *Handler) GetAdminMe(c *gin.Context) {
	username, _ := c.Get("admin_username")
	role, _ := c.Get("admin_role")
	roleStr, _ := role.(string)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"username":    username,
			"role":        roleStr,
			"permissions": h.getFeaturesForRole(roleStr),
		},
	})
}

func (h *Handler) GetRolePermissions(c *gin.Context) {
	role, _ := c.Get("admin_role")
	if role != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "error": "Only Super Admin can view role permissions"})
		return
	}

	matrix := make(map[string][]string, len(validAdminRoles))
	for r := range validAdminRoles {
		matrix[r] = h.getFeaturesForRole(r)
	}
	c.JSON(http.StatusOK, gin.H{
		"success":  true,
		"features": allAdminFeatures,
		"data":     matrix,
	})
}

type updateRolePermissionsRequest struct {
	Role     string   `json:"role" binding:"required"`
	Features []string `json:"features" binding:"required"`
}

func (h *Handler) UpdateRolePermissions(c *gin.Context) {
	callerRole, _ := c.Get("admin_role")
	if callerRole != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "error": "Only Super Admin can update role permissions"})
		return
	}

	var req updateRolePermissionsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "role and features are required"})
		return
	}

	targetRole, ok := normalizeAdminRole(req.Role)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid admin role"})
		return
	}
	if targetRole == "super_admin" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Super Admin always has full access"})
		return
	}

	allowedSet := make(map[string]struct{}, len(allAdminFeatures))
	for _, f := range allAdminFeatures {
		allowedSet[f] = struct{}{}
	}
	cleaned := make([]string, 0, len(req.Features))
	seen := make(map[string]struct{})
	for _, f := range req.Features {
		f = strings.TrimSpace(f)
		if _, valid := allowedSet[f]; valid {
			if _, dup := seen[f]; !dup {
				seen[f] = struct{}{}
				cleaned = append(cleaned, f)
			}
		}
	}

	rawJSON, _ := json.Marshal(cleaned)
	rec := AdminRolePermission{
		Role:         targetRole,
		FeaturesJSON: string(rawJSON),
	}
	if err := h.db.Save(&rec).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to save role permissions"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"role":     targetRole,
			"features": cleaned,
		},
	})
}
