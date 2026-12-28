package auth

import (
	"time"

	"gorm.io/gorm"
)

// User represents a registered user (Student or Admin)
type User struct {
	ID        uint           `gorm:"primaryKey" json:"id"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`

	// Platform Identity (Auto-generated at creation, never changes)
	StudentID string `gorm:"uniqueIndex;not null" json:"student_id"` // LS-xxxxxxxxxx
	Nickname  string `gorm:"uniqueIndex;not null" json:"nickname"`   // BravePanda42

	// Core Identity (All required at creation)
	Email          string `gorm:"uniqueIndex;not null" json:"email"`
	PasswordHash   string `gorm:"default:'OAUTH_GOOGLE'" json:"-"` // Never send password in JSON
	FirstName      string `gorm:"not null" json:"first_name"`
	LastName       string `gorm:"not null" json:"last_name"`
	NIC            string `gorm:"uniqueIndex;not null" json:"nic"`
	WhatsappNumber string `gorm:"not null" json:"whatsapp_number"`
	Role           string `gorm:"default:'student'" json:"role"` // 'student', 'admin'

	// Academic Profile (Stream + Medium required at creation)
	Stream    string `gorm:"not null" json:"stream"`
	Medium    string `gorm:"not null" json:"medium"`
	ALYear    string `json:"al_year"`    // Replaces exam_year + al_batch
	ALAttempt string `json:"al_attempt"` // 1st Attempt, 2nd Attempt, 3rd Attempt

	// Geographic (Collected later via Update Student)
	District string `json:"district"`
	School   string `json:"school"`
	City     string `json:"city"`

	// Demographics (Collected later via Update Student)
	Phone         string `json:"phone"`
	DateOfBirth   string `json:"date_of_birth"`
	Gender        string `json:"gender"`
	GuardianPhone string `json:"guardian_phone"`
	Picture        string `json:"picture,omitempty"`
	PendingPicture string `json:"pending_picture,omitempty"`
	PictureStatus  string `gorm:"index" json:"picture_status,omitempty"` // "", "pending", "approved", "rejected"
	GoogleID       string `gorm:"index" json:"google_id,omitempty"`

	// Gamification & Progress Metrics (persisted in Common Student DB)
	DayStreak    int        `gorm:"default:0" json:"day_streak"`
	IslandRank   int        `gorm:"default:0" json:"island_rank"`
	XP           int        `gorm:"default:0" json:"xp"`
	LastActiveAt *time.Time `gorm:"index" json:"last_active_at,omitempty"`

	// Incremented on password reset to invalidate all previously issued JWTs
	TokenVersion int `gorm:"not null;default:0" json:"-"`
}

// SSOTicket represents a short-lived token for cross-service authentication
type SSOTicket struct {
	ID        uint      `gorm:"primaryKey"`
	Ticket    string    `gorm:"uniqueIndex;not null"` // The random string (e.g., abc-123)
	StudentID string    `gorm:"not null"`             // Which user this ticket belongs to (LS-xxx)
	ExpiresAt time.Time `gorm:"not null"`             // Strict 60-second expiration
	CreatedAt time.Time
}

// UserSession stores student login and logout audit records in the common student DB.
type UserSession struct {
	ID          uint       `gorm:"primaryKey" json:"id"`
	UserID      uint       `gorm:"index;not null" json:"user_id"`
	StudentID   string     `gorm:"index;not null" json:"student_id"`
	TokenHash   string     `gorm:"uniqueIndex;size:64;not null" json:"-"` // SHA-256 hex digest of JWT
	LoginMethod string     `gorm:"size:32;not null;default:'password'" json:"login_method"`
	IPAddress   string     `gorm:"size:64" json:"ip_address"`
	UserAgent   string     `gorm:"type:text" json:"user_agent"`
	LoginAt     time.Time  `gorm:"index;not null" json:"login_at"`
	LogoutAt    *time.Time `gorm:"index" json:"logout_at,omitempty"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	Status      string     `gorm:"size:20;index;not null;default:'active'" json:"status"` // active | logged_out
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// PasswordResetToken stores hashed single-use password reset tokens with short expiry.
type PasswordResetToken struct {
	ID        uint      `gorm:"primaryKey"`
	UserID    uint      `gorm:"index;not null"`
	TokenHash string    `gorm:"uniqueIndex;size:64;not null"`
	ExpiresAt time.Time `gorm:"index;not null"`
	Used      bool      `gorm:"default:false;not null"`
	CreatedAt time.Time
}