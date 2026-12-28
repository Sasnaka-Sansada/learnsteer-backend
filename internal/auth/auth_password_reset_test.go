package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/middleware"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/platform/email"
	platformmw "github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/platform/middleware"
)

func setupResetTestDB(t *testing.T) (*Service, *Handler) {
	t.Helper()
	db := setupTestDB(t)
	if err := db.AutoMigrate(&PasswordResetToken{}, &UserSession{}); err != nil {
		t.Fatalf("Failed to auto-migrate reset models: %v", err)
	}
	svc := NewService(db)
	handler := NewHandler(svc)
	return svc, handler
}

func extractTokenFromLink(t *testing.T, resetLink string) string {
	t.Helper()
	u, err := url.Parse(resetLink)
	if err != nil {
		t.Fatalf("Failed to parse reset link %q: %v", resetLink, err)
	}
	tok := u.Query().Get("token")
	if tok == "" {
		t.Fatalf("Reset link %q missing token query param", resetLink)
	}
	return tok
}

func TestForgotAndResetPasswordFlow(t *testing.T) {
	svc, _ := setupResetTestDB(t)

	_, err := svc.CreateStudent(CreateStudentDTO{
		FirstName:      "Kasun",
		LastName:       "Perera",
		Email:          "kasun.reset@example.com",
		Password:       "oldpass123",
		NIC:            "200112345678",
		WhatsappNumber: "0771234567",
		Stream:         "Physical Science",
		Medium:         "English",
	})
	if err != nil {
		t.Fatalf("Failed to create test student: %v", err)
	}

	origSender := email.ResetEmailSender
	defer func() { email.ResetEmailSender = origSender }()

	var capturedEmail, capturedLink string
	sendCount := 0
	email.ResetEmailSender = func(toEmail, firstName, resetLink string) error {
		sendCount++
		capturedEmail = toEmail
		capturedLink = resetLink
		return nil
	}

	t.Run("Unknown email does not error and does not send email", func(t *testing.T) {
		if err := svc.RequestPasswordReset("nobody@example.com"); err != nil {
			t.Fatalf("Expected nil error for unknown email, got: %v", err)
		}
		if sendCount != 0 {
			t.Fatalf("Expected 0 emails sent, got %d", sendCount)
		}
	})

	t.Run("Valid email sends reset link, verifies, and resets password once", func(t *testing.T) {
		if err := svc.RequestPasswordReset("KASUN.RESET@example.com"); err != nil {
			t.Fatalf("RequestPasswordReset failed: %v", err)
		}
		if sendCount != 1 {
			t.Fatalf("Expected 1 email sent, got %d", sendCount)
		}
		if capturedEmail != "kasun.reset@example.com" {
			t.Fatalf("Expected email kasun.reset@example.com, got %s", capturedEmail)
		}

		rawToken := extractTokenFromLink(t, capturedLink)

		if err := svc.VerifyPasswordResetToken(rawToken); err != nil {
			t.Fatalf("Expected token to be valid, got: %v", err)
		}

		if err := svc.ResetPassword(rawToken, "newpass456"); err != nil {
			t.Fatalf("ResetPassword failed: %v", err)
		}

		// Old password must fail
		if _, _, err := svc.Login("kasun.reset@example.com", "oldpass123"); err == nil {
			t.Fatalf("Expected login with old password to fail")
		}

		// New password must succeed
		if _, _, err := svc.Login("kasun.reset@example.com", "newpass456"); err != nil {
			t.Fatalf("Expected login with new password to succeed, got: %v", err)
		}

		// Reusing token must fail
		if err := svc.ResetPassword(rawToken, "anotherpass789"); err == nil {
			t.Fatalf("Expected reusing spent token to fail")
		}
	})

	t.Run("Requesting a new token invalidates the previous token", func(t *testing.T) {
		if err := svc.RequestPasswordReset("kasun.reset@example.com"); err != nil {
			t.Fatalf("First request failed: %v", err)
		}
		firstToken := extractTokenFromLink(t, capturedLink)

		if err := svc.RequestPasswordReset("kasun.reset@example.com"); err != nil {
			t.Fatalf("Second request failed: %v", err)
		}
		secondToken := extractTokenFromLink(t, capturedLink)

		if err := svc.VerifyPasswordResetToken(firstToken); err == nil {
			t.Fatalf("Expected first token to be invalidated")
		}
		if err := svc.VerifyPasswordResetToken(secondToken); err != nil {
			t.Fatalf("Expected second token to be valid, got: %v", err)
		}
	})

	t.Run("Expired token is rejected", func(t *testing.T) {
		expiredRaw := "expired-token-value"
		if err := svc.db.Create(&PasswordResetToken{
			UserID:    1,
			TokenHash: hashResetToken(expiredRaw),
			ExpiresAt: time.Now().Add(-1 * time.Minute),
			Used:      false,
		}).Error; err != nil {
			t.Fatalf("Failed to seed expired token: %v", err)
		}

		if err := svc.VerifyPasswordResetToken(expiredRaw); err == nil {
			t.Fatalf("Expected expired token verification to fail")
		}
		if err := svc.ResetPassword(expiredRaw, "validpass123"); err == nil {
			t.Fatalf("Expected reset with expired token to fail")
		}
	})

	t.Run("Missing FRONTEND_URL fails in production without localhost fallback", func(t *testing.T) {
		t.Setenv("GIN_MODE", "release")
		t.Setenv("FRONTEND_URL", "")
		prevSendCount := sendCount

		if err := svc.RequestPasswordReset("kasun.reset@example.com"); err == nil {
			t.Fatalf("Expected error when FRONTEND_URL is missing in production")
		}
		if sendCount != prevSendCount {
			t.Fatalf("Expected no email sent when FRONTEND_URL is missing in production")
		}
	})
}

func TestResetPassword_ConcurrentDoubleUse(t *testing.T) {
	svc, _ := setupResetTestDB(t)
	sqlDB, err := svc.db.DB()
	if err != nil {
		t.Fatalf("Failed to get sql.DB: %v", err)
	}
	// SQLite in-memory DB requires a single connection to avoid transient table locks in goroutines.
	sqlDB.SetMaxOpenConns(1)

	user, err := svc.CreateStudent(CreateStudentDTO{
		FirstName:      "Saman",
		LastName:       "Kumara",
		Email:          "saman.race@example.com",
		Password:       "initialPass1",
		NIC:            "200312345678",
		WhatsappNumber: "0771111111",
		Stream:         "Physical Science",
		Medium:         "English",
	})
	if err != nil {
		t.Fatalf("Failed to create test student: %v", err)
	}

	rawToken := "concurrent-single-use-token"
	if err := svc.db.Create(&PasswordResetToken{
		UserID:    user.ID,
		TokenHash: hashResetToken(rawToken),
		ExpiresAt: time.Now().Add(15 * time.Minute),
		Used:      false,
	}).Error; err != nil {
		t.Fatalf("Failed to seed reset token: %v", err)
	}

	const workers = 5
	start := make(chan struct{})
	var wg sync.WaitGroup
	var successCount int32

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			if err := svc.ResetPassword(rawToken, fmt.Sprintf("newPass%d!", idx)); err == nil {
				atomic.AddInt32(&successCount, 1)
			}
		}(i)
	}

	close(start)
	wg.Wait()

	if successCount != 1 {
		t.Fatalf("Expected exactly 1 concurrent reset to succeed, got %d", successCount)
	}
}

func TestResetPassword_RevokesExistingSessionsAndTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc, handler := setupResetTestDB(t)

	middleware.SetTokenRevocationChecker(svc.IsTokenRevoked)
	middleware.SetTokenVersionChecker(svc.IsTokenVersionValid)
	platformmw.SetTokenRevocationChecker(svc.IsTokenRevoked)
	platformmw.SetTokenVersionChecker(svc.IsTokenVersionValid)
	defer func() {
		middleware.SetTokenRevocationChecker(nil)
		middleware.SetTokenVersionChecker(nil)
		platformmw.SetTokenRevocationChecker(nil)
		platformmw.SetTokenVersionChecker(nil)
	}()

	user, err := svc.CreateStudent(CreateStudentDTO{
		FirstName:      "Dilshan",
		LastName:       "Fernando",
		Email:          "dilshan@example.com",
		Password:       "beforeReset1",
		NIC:            "200412345678",
		WhatsappNumber: "0772222222",
		Stream:         "Commerce",
		Medium:         "English",
	})
	if err != nil {
		t.Fatalf("Failed to create test student: %v", err)
	}

	// Active tracked session token
	activeToken, _, err := svc.Login(user.Email, "beforeReset1")
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}
	if _, err := svc.RecordLogin(user, activeToken, "password", "127.0.0.1", "test-agent"); err != nil {
		t.Fatalf("RecordLogin failed: %v", err)
	}

	// Legacy token (no "tv" claim and no UserSession row)
	legacyJWT := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub":        user.ID,
		"student_id": user.StudentID,
		"role":       user.Role,
		"exp":        time.Now().Add(time.Hour).Unix(),
		"iat":        time.Now().Unix(),
	})
	legacyToken, err := legacyJWT.SignedString([]byte(os.Getenv("JWT_SECRET")))
	if err != nil {
		t.Fatalf("Failed to sign legacy token: %v", err)
	}

	r := gin.New()
	v1 := r.Group("/api/v1")
	handler.RegisterRoutes(v1)
	protected := v1.Group("/platform-check")
	protected.Use(platformmw.AuthMiddleware())
	protected.GET("", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	checkStatus := func(path, tok string, expected int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != expected {
			t.Fatalf("%s expected %d, got %d: %s", path, expected, w.Code, w.Body.String())
		}
	}

	// Both tokens work before password reset
	checkStatus("/api/v1/auth/me", activeToken, http.StatusOK)
	checkStatus("/api/v1/platform-check", legacyToken, http.StatusOK)

	// Seed two unused reset tokens to confirm both are invalidated on reset
	tok1 := "reset-tok-1"
	tok2 := "reset-tok-2"
	for _, raw := range []string{tok1, tok2} {
		if err := svc.db.Create(&PasswordResetToken{
			UserID:    user.ID,
			TokenHash: hashResetToken(raw),
			ExpiresAt: time.Now().Add(15 * time.Minute),
			Used:      false,
		}).Error; err != nil {
			t.Fatalf("Failed to seed token: %v", err)
		}
	}

	if err := svc.ResetPassword(tok1, "afterReset123"); err != nil {
		t.Fatalf("ResetPassword failed: %v", err)
	}

	// Remaining unused token must be invalidated
	if err := svc.VerifyPasswordResetToken(tok2); err == nil {
		t.Fatalf("Expected other unused reset token to be invalidated after reset")
	}

	// Active UserSession must be logged_out
	var sess UserSession
	if err := svc.db.Where("token_hash = ?", HashToken(activeToken)).First(&sess).Error; err != nil {
		t.Fatalf("Failed to load session: %v", err)
	}
	if sess.Status != "logged_out" || sess.LogoutAt == nil {
		t.Fatalf("Expected session to be logged_out after reset, got %+v", sess)
	}

	// Both old tokens must be rejected by RequireAuth and AuthMiddleware
	checkStatus("/api/v1/auth/me", activeToken, http.StatusUnauthorized)
	checkStatus("/api/v1/auth/me", legacyToken, http.StatusUnauthorized)
	checkStatus("/api/v1/platform-check", activeToken, http.StatusUnauthorized)
	checkStatus("/api/v1/platform-check", legacyToken, http.StatusUnauthorized)

	// New login after reset must work immediately (even within the same second)
	freshToken, _, err := svc.Login(user.Email, "afterReset123")
	if err != nil {
		t.Fatalf("Fresh login after reset failed: %v", err)
	}
	checkStatus("/api/v1/auth/me", freshToken, http.StatusOK)
	checkStatus("/api/v1/platform-check", freshToken, http.StatusOK)
}

func TestForgotPasswordHTTPHandlers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc, handler := setupResetTestDB(t)

	_, err := svc.CreateStudent(CreateStudentDTO{
		FirstName:      "Nimali",
		LastName:       "Silva",
		Email:          "nimali@example.com",
		Password:       "secret123",
		NIC:            "200212345678",
		WhatsappNumber: "0779876543",
		Stream:         "Bio Science",
		Medium:         "English",
	})
	if err != nil {
		t.Fatalf("Failed to create test student: %v", err)
	}

	origSender := email.ResetEmailSender
	defer func() { email.ResetEmailSender = origSender }()

	var capturedLink string
	email.ResetEmailSender = func(toEmail, firstName, resetLink string) error {
		capturedLink = resetLink
		return nil
	}

	r := gin.New()
	v1 := r.Group("/api/v1")
	handler.RegisterRoutes(v1)

	postJSON := func(path string, payload interface{}, remoteIP string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if remoteIP != "" {
			req.RemoteAddr = remoteIP + ":12345"
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// 1. POST /forgot-password
	w := postJSON("/api/v1/auth/forgot-password", map[string]string{"email": "nimali@example.com"}, "10.0.0.1")
	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK from forgot-password, got %d: %s", w.Code, w.Body.String())
	}

	// 2. Per-(IP, email) cooldown rejects immediate repeat
	w2 := postJSON("/api/v1/auth/forgot-password", map[string]string{"email": "nimali@example.com"}, "10.0.0.1")
	if w2.Code != http.StatusTooManyRequests {
		t.Fatalf("Expected 429 Too Many Requests on repeat, got %d: %s", w2.Code, w2.Body.String())
	}

	// 3. Per-email limit across different IPs (max 3 per 15m; 1st already used above)
	if w := postJSON("/api/v1/auth/forgot-password", map[string]string{"email": "nimali@example.com"}, "10.0.0.2"); w.Code != http.StatusOK {
		t.Fatalf("Expected 2nd email request from new IP to succeed, got %d", w.Code)
	}
	if w := postJSON("/api/v1/auth/forgot-password", map[string]string{"email": "nimali@example.com"}, "10.0.0.3"); w.Code != http.StatusOK {
		t.Fatalf("Expected 3rd email request from new IP to succeed, got %d", w.Code)
	}
	if w := postJSON("/api/v1/auth/forgot-password", map[string]string{"email": "nimali@example.com"}, "10.0.0.4"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("Expected 4th email request across IPs to return 429, got %d", w.Code)
	}

	// 4. Overall per-IP limit across different emails (max 10 per 15m)
	for i := 0; i < resetIPMaxRequests; i++ {
		resp := postJSON("/api/v1/auth/forgot-password", map[string]string{"email": fmt.Sprintf("user%d@example.com", i)}, "10.0.1.99")
		if resp.Code != http.StatusOK {
			t.Fatalf("Expected IP request %d to return 200, got %d", i+1, resp.Code)
		}
	}
	if resp := postJSON("/api/v1/auth/forgot-password", map[string]string{"email": "overflow@example.com"}, "10.0.1.99"); resp.Code != http.StatusTooManyRequests {
		t.Fatalf("Expected request past per-IP limit to return 429, got %d", resp.Code)
	}

	// 5. GET /verify-reset-token must NOT be registered; POST /verify-reset-token with JSON body works
	tok := extractTokenFromLink(t, capturedLink)
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/verify-reset-token?token="+tok, nil)
	getW := httptest.NewRecorder()
	r.ServeHTTP(getW, getReq)
	if getW.Code == http.StatusOK {
		t.Fatalf("Expected GET /verify-reset-token not to be allowed, got 200")
	}

	w3 := postJSON("/api/v1/auth/verify-reset-token", map[string]string{"token": tok}, "10.0.0.1")
	if w3.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK from POST /verify-reset-token, got %d: %s", w3.Code, w3.Body.String())
	}

	// 6. POST /reset-password
	w4 := postJSON("/api/v1/auth/reset-password", map[string]string{
		"token":        tok,
		"new_password": "brandNewPassword1",
	}, "10.0.0.1")
	if w4.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK from reset-password, got %d: %s", w4.Code, w4.Body.String())
	}

	// 7. Email send failure still returns the exact same generic 200 reply
	email.ResetEmailSender = func(toEmail, firstName, resetLink string) error {
		return errors.New("smtp connection failed")
	}
	freshHandler := NewHandler(svc)
	rFail := gin.New()
	freshHandler.RegisterRoutes(rFail.Group("/api/v1"))
	failBody, _ := json.Marshal(map[string]string{"email": "nimali@example.com"})
	reqFail := httptest.NewRequest(http.MethodPost, "/api/v1/auth/forgot-password", bytes.NewReader(failBody))
	reqFail.Header.Set("Content-Type", "application/json")
	wFail := httptest.NewRecorder()
	rFail.ServeHTTP(wFail, reqFail)
	if wFail.Code != http.StatusOK {
		t.Fatalf("Expected generic 200 OK even when email sending fails, got %d: %s", wFail.Code, wFail.Body.String())
	}
	var failResp struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(wFail.Body.Bytes(), &failResp); err != nil {
		t.Fatalf("Failed to parse failure response: %v", err)
	}
	if !failResp.Success || failResp.Message != genericResetOKMessage {
		t.Fatalf("Expected generic message %q, got %+v", genericResetOKMessage, failResp)
	}
}
