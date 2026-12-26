package auth

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/platform/email"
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

	// 1. POST /forgot-password
	body, _ := json.Marshal(map[string]string{"email": "nimali@example.com"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/forgot-password", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK from forgot-password, got %d: %s", w.Code, w.Body.String())
	}

	// 2. Rate limit check on immediate repeat
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/forgot-password", bytes.NewReader(body))
	req2.Header.Set("Content-Type", "application/json")
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)

	if w2.Code != http.StatusTooManyRequests {
		t.Fatalf("Expected 429 Too Many Requests, got %d: %s", w2.Code, w2.Body.String())
	}

	// 3. GET /verify-reset-token
	tok := extractTokenFromLink(t, capturedLink)
	req3 := httptest.NewRequest(http.MethodGet, "/api/v1/auth/verify-reset-token?token="+tok, nil)
	w3 := httptest.NewRecorder()
	r.ServeHTTP(w3, req3)

	if w3.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK from verify-reset-token, got %d: %s", w3.Code, w3.Body.String())
	}

	// 4. POST /reset-password
	resetBody, _ := json.Marshal(map[string]string{
		"token":        tok,
		"new_password": "brandNewPassword1",
	})
	req4 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/reset-password", bytes.NewReader(resetBody))
	req4.Header.Set("Content-Type", "application/json")
	w4 := httptest.NewRecorder()
	r.ServeHTTP(w4, req4)

	if w4.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK from reset-password, got %d: %s", w4.Code, w4.Body.String())
	}
}
