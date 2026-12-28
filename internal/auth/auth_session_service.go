package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"time"

	"gorm.io/gorm"
)

// HashToken returns the lowercase SHA-256 hex digest of a raw JWT string.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// RecordLogin persists a new active UserSession record in the student DB.
// Errors are logged and returned, allowing callers to treat audit logging as non-fatal if desired.
func (s *Service) RecordLogin(user *User, rawToken, loginMethod, ipAddress, userAgent string) (*UserSession, error) {
	if user == nil || rawToken == "" {
		return nil, errors.New("user and token are required")
	}
	if loginMethod == "" {
		loginMethod = "password"
	}

	now := time.Now()
	expiresAt := now.Add(24 * time.Hour)
	session := &UserSession{
		UserID:      user.ID,
		StudentID:   user.StudentID,
		TokenHash:   HashToken(rawToken),
		LoginMethod: loginMethod,
		IPAddress:   ipAddress,
		UserAgent:   userAgent,
		LoginAt:     now,
		ExpiresAt:   &expiresAt,
		Status:      "active",
	}

	if err := s.db.Create(session).Error; err != nil {
		log.Printf("⚠️ Failed to record login session for user %d: %v", user.ID, err)
		return nil, err
	}
	RecalculateUserStats(s.db, user.ID)
	return session, nil
}

// RecordLogout marks the session matching rawToken as logged_out and records LogoutAt.
// If no prior login record exists (e.g. token issued before session tracking was enabled),
// it creates a logged_out session record so the logout event and token revocation are still persisted.
func (s *Service) RecordLogout(userID uint, studentID, rawToken, ipAddress, userAgent string, tokenIAT, tokenExp int64) (*UserSession, error) {
	if rawToken == "" {
		return nil, errors.New("token is required")
	}

	tokenHash := HashToken(rawToken)
	now := time.Now()

	var session UserSession
	err := s.db.Where("token_hash = ?", tokenHash).First(&session).Error
	if err == nil {
		session.LogoutAt = &now
		session.Status = "logged_out"
		if session.IPAddress == "" && ipAddress != "" {
			session.IPAddress = ipAddress
		}
		if session.UserAgent == "" && userAgent != "" {
			session.UserAgent = userAgent
		}
		if err := s.db.Save(&session).Error; err != nil {
			return nil, err
		}
		return &session, nil
	}

	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	// Token was issued before session tracking existed — still record logout + revocation
	loginAt := now
	if tokenIAT > 0 {
		loginAt = time.Unix(tokenIAT, 0)
	}
	var expiresAt *time.Time
	if tokenExp > 0 {
		t := time.Unix(tokenExp, 0)
		expiresAt = &t
	}

	session = UserSession{
		UserID:      userID,
		StudentID:   studentID,
		TokenHash:   tokenHash,
		LoginMethod: "unknown",
		IPAddress:   ipAddress,
		UserAgent:   userAgent,
		LoginAt:     loginAt,
		LogoutAt:    &now,
		ExpiresAt:   expiresAt,
		Status:      "logged_out",
	}
	if err := s.db.Create(&session).Error; err != nil {
		return nil, err
	}
	return &session, nil
}

// IsTokenRevoked returns true if the given SHA-256 token hash has been logged out.
func (s *Service) IsTokenRevoked(tokenHash string) bool {
	if tokenHash == "" {
		return false
	}
	var count int64
	if err := s.db.Model(&UserSession{}).
		Where("token_hash = ? AND status = ?", tokenHash, "logged_out").
		Count(&count).Error; err != nil {
		return false
	}
	return count > 0
}

// IsTokenVersionValid returns true if the JWT's token version matches the user's current TokenVersion.
func (s *Service) IsTokenVersionValid(userID uint, tokenVersion int) bool {
	if userID == 0 || s.db == nil {
		return false
	}
	var user User
	if err := s.db.Select("id, token_version").First(&user, userID).Error; err != nil {
		return false
	}
	return user.TokenVersion == tokenVersion
}

// TouchUserActivity updates users.last_active_at at most once every 2 minutes per user.
func (s *Service) TouchUserActivity(studentID string) {
	if studentID == "" || s.db == nil {
		return
	}
	now := time.Now()
	cutoff := now.Add(-2 * time.Minute)
	s.db.Model(&User{}).
		Where("student_id = ? AND (last_active_at IS NULL OR last_active_at < ?)", studentID, cutoff).
		UpdateColumn("last_active_at", now)
}
