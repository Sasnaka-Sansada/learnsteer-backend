package auth

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/middleware"
	"gorm.io/gorm"
)

func TestLoginAndLogoutSessionLifecycle(t *testing.T) {
	os.Setenv("JWT_SECRET", "test-logout-secret-key")
	defer middleware.SetTokenRevocationChecker(nil)

	db, err := gorm.Open(sqlite.Open("file:auth_logout_test?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&User{}, &SSOTicket{}, &UserSession{}); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	svc := NewService(db)
	handler := NewHandler(svc)
	middleware.SetTokenRevocationChecker(svc.IsTokenRevoked)

	// Seed a student
	user, err := svc.CreateStudent(CreateStudentDTO{
		FirstName:      "Flash",
		LastName:       "Viper",
		Email:          "flash.viper@example.com",
		Password:       "secret123",
		NIC:            "200012345678",
		WhatsappNumber: "0771234567",
		Stream:         "Bio Science",
		Medium:         "Sinhala",
	})
	if err != nil {
		t.Fatalf("CreateStudent failed: %v", err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	v1 := r.Group("/api/v1")
	handler.RegisterRoutes(v1)

	// 1. Login via POST /api/v1/auth/login -> creates an active UserSession
	loginBody, _ := json.Marshal(LoginRequest{
		Identifier: user.Email,
		Password:   "secret123",
	})
	loginReq, _ := http.NewRequest("POST", "/api/v1/auth/login", bytes.NewBuffer(loginBody))
	loginReq.Header.Set("Content-Type", "application/json")
	loginReq.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X)")
	loginW := httptest.NewRecorder()
	r.ServeHTTP(loginW, loginReq)

	if loginW.Code != http.StatusOK {
		t.Fatalf("expected 200 on login, got %d: %s", loginW.Code, loginW.Body.String())
	}

	var loginResp struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(loginW.Body.Bytes(), &loginResp); err != nil || loginResp.Token == "" {
		t.Fatalf("failed to parse login token: %v", err)
	}

	var sess UserSession
	if err := db.Where("token_hash = ?", HashToken(loginResp.Token)).First(&sess).Error; err != nil {
		t.Fatalf("expected active UserSession after login, got err: %v", err)
	}
	if sess.Status != "active" || sess.LoginMethod != "password" || sess.UserID != user.ID || sess.LogoutAt != nil {
		t.Fatalf("unexpected session after login: %+v", sess)
	}

	// 2. Logout via POST /api/v1/auth/logout with empty body (Content-Length: 0) and Content-Type: application/json
	logoutReq, _ := http.NewRequest("POST", "/api/v1/auth/logout", nil)
	logoutReq.Header.Set("Authorization", "Bearer "+loginResp.Token)
	logoutReq.Header.Set("Content-Type", "application/json")
	logoutReq.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X)")
	logoutW := httptest.NewRecorder()
	r.ServeHTTP(logoutW, logoutReq)

	if logoutW.Code != http.StatusOK {
		t.Fatalf("expected 200 on logout, got %d: %s", logoutW.Code, logoutW.Body.String())
	}

	var updatedSess UserSession
	if err := db.Where("token_hash = ?", HashToken(loginResp.Token)).First(&updatedSess).Error; err != nil {
		t.Fatalf("failed to fetch updated session: %v", err)
	}
	if updatedSess.Status != "logged_out" || updatedSess.LogoutAt == nil {
		t.Fatalf("expected logged_out session with LogoutAt set, got %+v", updatedSess)
	}

	// 3. Reusing the logged-out token on /api/v1/auth/me MUST be rejected with 401
	meReq, _ := http.NewRequest("GET", "/api/v1/auth/me", nil)
	meReq.Header.Set("Authorization", "Bearer "+loginResp.Token)
	meW := httptest.NewRecorder()
	r.ServeHTTP(meW, meReq)

	if meW.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for logged-out token on /me, got %d: %s", meW.Code, meW.Body.String())
	}

	// 4. Logout for a pre-existing token (no prior login row in user_sessions) still succeeds & records logout
	user2, err := svc.CreateStudent(CreateStudentDTO{
		FirstName:      "Legacy",
		LastName:       "Student",
		Email:          "legacy.student@example.com",
		Password:       "secret123",
		NIC:            "200099999999",
		WhatsappNumber: "0779999999",
		Stream:         "Bio Science",
		Medium:         "Sinhala",
	})
	if err != nil {
		t.Fatalf("CreateStudent user2 failed: %v", err)
	}
	legacyToken, err := svc.generateJWT(*user2)
	if err != nil {
		t.Fatalf("generateJWT failed: %v", err)
	}
	legacyLogoutReq, _ := http.NewRequest("POST", "/api/v1/auth/logout", nil)
	legacyLogoutReq.Header.Set("Authorization", "Bearer "+legacyToken)
	legacyLogoutReq.Header.Set("Content-Type", "application/json")
	legacyLogoutW := httptest.NewRecorder()
	r.ServeHTTP(legacyLogoutW, legacyLogoutReq)

	if legacyLogoutW.Code != http.StatusOK {
		t.Fatalf("expected 200 on legacy token logout, got %d: %s", legacyLogoutW.Code, legacyLogoutW.Body.String())
	}
	if !svc.IsTokenRevoked(HashToken(legacyToken)) {
		t.Fatalf("expected legacy token to be marked revoked after logout")
	}
}
