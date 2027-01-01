package main

import (
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-contrib/gzip"
	"github.com/gin-gonic/gin"

	"github.com/joho/godotenv"

	// Internal Modules
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/admin"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/auth"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/dashboard"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/examshub"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/lesson"
	authmw "github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/middleware"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/platform/database"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/platform/metrics"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/platform/middleware" // Added Middleware
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/progress"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/quiz"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/submission"
)

func main() {
	// 0. Set Global Application Timezone to Sri Lanka (+05:30)
	// This forces time.Now() to always use IST (+05:30) for all timestamps
	loc, err := time.LoadLocation("Asia/Colombo")
	if err != nil {
		loc = time.FixedZone("Asia/Colombo", 5*3600+30*60)
		log.Printf("⚠️  Could not load Asia/Colombo tzdata, using fixed offset +05:30: %v", err)
	}
	time.Local = loc
	log.Println("🕒 System timezone set to Asia/Colombo (+05:30)")

	// 0. Load Environment Variables
	if err := godotenv.Load(); err != nil {
		log.Println("⚠️  No .env file found, relying on system environment variables")
	}

	// 1. DB Connection (Primary: Common Student DB - Read/Write)
	db, err := database.NewPostgresDB()
	if err != nil {
		log.Fatalf("❌ Database initialization failed: %v", err)
	}

	// 1b. Secondary DB Connection (Strapi CMS DB - Read-Only)
	cmsDB, cmsErr := database.NewCMSReadOnlyDB()
	if cmsErr != nil {
		log.Printf("⚠️ Strapi CMS Read-Only DB initialization warning: %v", cmsErr)
	}

	// 2. Migrations (Run in background to guarantee instant Heroku port binding)
	go func() {
		log.Println("🔄 Running database AutoMigrate in background...")
		if err := db.AutoMigrate(
			&auth.User{},
			&quiz.Quiz{},
			&quiz.Question{},
			&submission.Submission{},
			&submission.Answer{},
			&quiz.Option{},
			&auth.SSOTicket{},
			&auth.UserSession{},
			&lesson.Subject{},
			&lesson.Unit{},
			&lesson.Lesson{},
			&lesson.LessonNote{},
			&lesson.LessonResource{},
			&lesson.UserLessonProgress{},
			&lesson.RevisionModule{},
			&lesson.PastPaper{},
			&lesson.LessonQA{},
			&lesson.AppConfig{},
			&admin.FeatureEvent{},
			&admin.PlatformAdmin{},
			&admin.AdminInviteCode{},
			&admin.AdminRolePermission{},
		); err != nil {
			log.Printf("⚠️ Background migration warning: %v", err)
		} else {
			log.Println("✅ Database migration completed successfully")
		}
	}()

	// 3. Initialize Services & Handlers (Dependency Injection)
	// Auth Module
	authService := auth.NewService(db)
	authHandler := auth.NewHandler(authService)
	authmw.SetTokenRevocationChecker(authService.IsTokenRevoked)
	authmw.SetActivityTracker(authService.TouchUserActivity)

	// Quiz Module (reads quizzes/questions/options from Strapi CMS DB when configured; attempts/leaderboards from Common Student DB)
	quizService := quiz.NewService(db)
	quizService.SetCMSDB(cmsDB)
	quizHandler := quiz.NewHandler(quizService)

	// Submission Module (grades & hydrates quiz metadata from Strapi CMS DB via quizService; stores submissions/answers in Common Student DB)
	submissionService := submission.NewService(db)
	submissionService.SetQuizService(quizService)
	submissionHandler := submission.NewHandler(submissionService)

	// Lesson Module (reads subjects/units/lessons/notes/resources from Strapi CMS DB when configured; progress/Q&A from Common Student DB)
	lessonService := lesson.NewService(db)
	lessonService.SetCMSDB(cmsDB)
	lessonHandler := lesson.NewHandler(lessonService)

	// Dashboard Module
	dashboardService := dashboard.NewService(db)
	dashboardHandler := dashboard.NewHandler(dashboardService)

	// Exams Hub Module
	examsHubService := examshub.NewService(db)
	examsHubHandler := examshub.NewHandler(examsHubService)

	// Progress & Achievements Module
	progressService := progress.NewService(db)
	progressHandler := progress.NewHandler(progressService)

	// Platform Admin Module (separate auth system)
	adminHandler := admin.NewHandler(db)

	// 4. Setup Router
	r := gin.Default()
	// Metrics go first so every request is measured.
	r.Use(metrics.Middleware())
	r.Use(gzip.Gzip(gzip.DefaultCompression))

	// Configure CORS (Important for React Frontend)
	config := cors.DefaultConfig()
	allowedOrigins := []string{"http://localhost:5173", "http://localhost:3000", "http://localhost:5174", "https://ss-ls20.vercel.app"}
	if extraOrigins := strings.TrimSpace(os.Getenv("CORS_ALLOWED_ORIGINS")); extraOrigins != "" {
		for _, origin := range strings.Split(extraOrigins, ",") {
			if trimmed := strings.TrimSpace(origin); trimmed != "" {
				allowedOrigins = append(allowedOrigins, trimmed)
			}
		}
	}
	config.AllowOrigins = allowedOrigins
	config.AllowCredentials = true
	config.AllowHeaders = []string{"Origin", "Content-Length", "Content-Type", "Authorization"}
	config.AllowMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}
	r.Use(cors.New(config))

	// Prometheus scrape endpoint and database pool metrics
	if sqlDB, err := db.DB(); err == nil {
		metrics.RegisterDB(sqlDB, "main")
	}
	if cmsDB != nil {
		if sqlDB, err := cmsDB.DB(); err == nil {
			metrics.RegisterDB(sqlDB, "cms")
		}
	}
	r.GET(metrics.Path, metrics.Handler(strings.TrimSpace(os.Getenv("METRICS_TOKEN"))))

	// Register Auth routes at both /api and /api/v1 for frontend compatibility
	apiGroup := r.Group("/api")
	authHandler.RegisterRoutes(apiGroup)

	v1 := r.Group("/api/v1")
	{
		// ----------------------------
		// A. Public Routes (No Login)
		// ----------------------------

		// 1. Health Check
		v1.GET("/health", func(c *gin.Context) {
			cmsStatus := "not_configured"
			if cmsDB != nil {
				if sqlDB, err := cmsDB.DB(); err == nil && sqlDB.Ping() == nil {
					cmsStatus = "connected"
				} else {
					cmsStatus = "disconnected"
				}
			}
			c.JSON(http.StatusOK, gin.H{
				"status":       "up",
				"database":     "connected",
				"cms_database": cmsStatus,
				"time":         time.Now().Format(time.RFC3339),
			})
		})

		// 2. Pre-Warm / Wakeup Endpoint (Public)
		// Triggers the DB to wake up from scale-to-zero
		v1.GET("/wakeup", quizHandler.WakeUp)

		// 3. Auth Routes (Register, Login, Google Auth)
		authHandler.RegisterRoutes(v1)

		// 4. Interactive Swagger UI & OpenAPI Specification
		swaggerFile := func(filename string) gin.HandlerFunc {
			return func(c *gin.Context) {
				candidates := []string{
					filename,
					filepath.Join("..", "..", filename),
				}

				for _, filePath := range candidates {
					if info, err := os.Stat(filePath); err == nil && !info.IsDir() {
						c.File(filePath)
						return
					}
				}

				c.JSON(http.StatusNotFound, gin.H{
					"success": false,
					"message": "Swagger documentation file not found",
					"file":    filename,
				})
			}
		}

		v1.GET("/swagger.json", swaggerFile("swagger.json"))
		v1.GET("/swagger.yaml", swaggerFile("swagger.yaml"))
		v1.GET("/docs", func(c *gin.Context) {
			html := `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="UTF-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>LearnSteer API — Swagger Documentation</title>
  <link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5/swagger-ui.css" />
  <link rel="icon" type="image/png" href="https://unpkg.com/swagger-ui-dist@5/favicon-32x32.png" />
  <style>body { margin: 0; background: #fafafa; }</style>
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://unpkg.com/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
  <script>
    window.onload = () => {
      SwaggerUIBundle({
        url: '/api/v1/swagger.json',
        dom_id: '#swagger-ui',
        deepLinking: true,
        presets: [SwaggerUIBundle.presets.apis],
        layout: 'BaseLayout'
      });
    };
  </script>
</body>
</html>`
			c.Header("Content-Type", "text/html; charset=utf-8")
			c.String(http.StatusOK, html)
		})

		// 5. Public Platform Configurations (Server-Driven Landing, About, Contact)
		v1.GET("/public/config", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"data": gin.H{
					"platform_name": "LearnSteer by Sasnaka Sansada",
					"tagline":       "Free A/L Students Sri Lanka - Learn Smarter. Score Higher.",
					"description":   "The all-in-one free self-learning portal for Sri Lankan A/L students - videos, past papers, revision notes & mock exams.",
					"badge":         "Official Platform For Sri Lankan Students",
					"stats": gin.H{
						"students_enrolled":    "+50,000",
						"video_lessons":        "+1,200",
						"past_papers":          "+500",
						"island_rank_coverage": "99.8%",
					},
				},
			})
		})

		v1.GET("/public/about", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"data": gin.H{
					"title":   "About Sasnaka Sansada LearnSteer",
					"mission": "Empowering every Sri Lankan Advanced Level student with world-class, free educational resources.",
					"vision":  "Bridging the educational inequality gap across all 25 districts through technology and peer mentorship.",
					"story":   "Sasnaka Sansada is a non-profit youth organization committed to uplifting educational standards across Sri Lanka.",
					"pillars": []string{"High Quality Video Lessons", "Structured Revision Notes", "Island-wide Mock Exams", "Real-Time Ranking & Z-Score Diagnostics"},
				},
			})
		})

		v1.GET("/public/contact", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"data": gin.H{
					"email":          "support@learnsteer.lk",
					"phone":          "+94 11 234 5678",
					"hotline":        "+94 77 123 4567",
					"office_address": "Sasnaka Sansada Headquarters, Colombo, Sri Lanka",
					"working_hours":  "Monday - Saturday: 8:30 AM - 5:30 PM",
				},
			})
		})

		// ----------------------------
		// Platform Admin Routes (separate admin JWT auth)
		adminHandler.RegisterRoutes(v1)

		// B. Protected Routes (Login Required)
		// ----------------------------
		protected := v1.Group("/")
		protected.Use(middleware.AuthMiddleware())
		{
			// Quiz, Submission, Lesson, and Dashboard Routes
			// Require a valid 'Authorization: Bearer <token>' header
			quizHandler.RegisterRoutes(protected)
			submissionHandler.RegisterRoutes(protected)
			lessonHandler.RegisterRoutes(protected)
			dashboardHandler.RegisterRoutes(protected)
			examsHubHandler.RegisterRoutes(protected)
			progressHandler.RegisterRoutes(protected)
		}
	}

	// 6. Start Server
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	log.Printf("🚀 Starting ss-quiz-platform on port %s", port)
	if err := r.Run(":" + port); err != nil {
		log.Fatalf("Failed to start server: %v", err)
	}
}
