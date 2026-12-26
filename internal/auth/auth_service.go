package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math/big"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/platform/email"
	"golang.org/x/crypto/bcrypt"
	"google.golang.org/api/idtoken"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Service struct remains the same
type Service struct {
	db *gorm.DB
}

func NewService(db *gorm.DB) *Service {
	return &Service{db: db}
}

// ---------------------------------------------------------------------------
// Student ID & Nickname Generators
// ---------------------------------------------------------------------------

// generateStudentID creates a unique LS-xxxxxxxxxx platform identifier
func generateStudentID() (string, error) {
	const charset = "abcdefghjkmnpqrstuvwxyz23456789" // Ambiguity-safe (no 0/o/1/l/i)
	const length = 10
	b := make([]byte, length)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(charset))))
		if err != nil {
			return "", err
		}
		b[i] = charset[n.Int64()]
	}
	return "LS-" + string(b), nil
}

// Adjective + Animal word lists for cartoon-themed nicknames
var adjectives = []string{
	"Brave", "Swift", "Clever", "Mighty", "Lucky", "Cosmic", "Blazing", "Turbo", "Epic", "Super",
	"Hyper", "Mega", "Ultra", "Astro", "Nitro", "Pixel", "Neon", "Thunder", "Storm", "Flash",
	"Sonic", "Rocket", "Stellar", "Zen", "Quantum", "Mystic", "Crystal", "Shadow", "Golden", "Silver",
	"Frost", "Ember", "Nova", "Volt", "Blaze", "Apex", "Prime", "Chill", "Dusk", "Dawn",
	"Iron", "Steel", "Aqua", "Solar", "Lunar", "Arctic", "Rapid", "Bold", "Noble", "Vivid",
}

var animals = []string{
	"Panda", "Fox", "Owl", "Tiger", "Eagle", "Falcon", "Wolf", "Bear", "Shark", "Phoenix",
	"Dragon", "Lion", "Hawk", "Dolphin", "Koala", "Penguin", "Rabbit", "Turtle", "Cheetah", "Panther",
	"Otter", "Lynx", "Raven", "Cobra", "Gecko", "Puma", "Bison", "Crane", "Parrot", "Jaguar",
	"Whale", "Husky", "Badger", "Viper", "Mantis", "Toucan", "Condor", "Ibis", "Flamingo", "Chameleon",
}

// generateNickname creates a cartoon-themed nickname like BravePanda42
func generateNickname() (string, error) {
	adjIdx, err := rand.Int(rand.Reader, big.NewInt(int64(len(adjectives))))
	if err != nil {
		return "", err
	}
	aniIdx, err := rand.Int(rand.Reader, big.NewInt(int64(len(animals))))
	if err != nil {
		return "", err
	}
	numVal, err := rand.Int(rand.Reader, big.NewInt(90)) // 10–99
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%s%d", adjectives[adjIdx.Int64()], animals[aniIdx.Int64()], numVal.Int64()+10), nil
}

// ---------------------------------------------------------------------------
// DTOs (Data Transfer Objects)
// ---------------------------------------------------------------------------

// CreateStudentDTO holds data needed for student creation
type CreateStudentDTO struct {
	FirstName      string
	LastName       string
	Email          string
	Password       string
	NIC            string
	WhatsappNumber string
	Stream         string
	Medium         string
}

// ErrNICAlreadyExists is returned when updating a profile with an NIC owned by another user.
var ErrNICAlreadyExists = errors.New("NIC already registered to another account")

var (
	sriLankanNICRe         = regexp.MustCompile(`^(?:\d{9}[VX]|\d{12})$`)
	googlePlaceholderNICRe = regexp.MustCompile(`(?i)^G-[0-9a-f]{18}$`)
)

func normalizeNIC(raw string) string {
	return strings.ToUpper(strings.Join(strings.Fields(raw), ""))
}

func isPlaceholderNIC(nic string) bool {
	trimmed := strings.TrimSpace(nic)
	if trimmed == "" || strings.EqualFold(trimmed, "N/A") {
		return true
	}
	return googlePlaceholderNICRe.MatchString(trimmed)
}

// UpdateStudentDTO holds data for profile completion (all optional)
type UpdateStudentDTO struct {
	FirstName      string
	LastName       string
	NIC            string
	Phone          string
	WhatsappNumber string
	District       string
	School         string
	City           string
	Stream         string
	Medium         string
	ALYear         string
	ALAttempt      string
	DateOfBirth    string
	Gender         string
	GuardianPhone  string
	Picture        string
	RemovePicture  bool
}

// ---------------------------------------------------------------------------
// Create Student (replaces Register)
// ---------------------------------------------------------------------------

// CreateStudent creates a new student account with auto-generated StudentID and Nickname
func (s *Service) CreateStudent(req CreateStudentDTO) (*User, error) {
	// 1. Check if email already exists
	var existing User
	if err := s.db.Where("email = ?", req.Email).First(&existing).Error; err == nil {
		return nil, errors.New("email already registered")
	}

	// 2. Check if NIC already exists
	if err := s.db.Where("nic = ?", req.NIC).First(&existing).Error; err == nil {
		return nil, errors.New("NIC already registered")
	}

	// 3. Hash Password
	hashed, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}

	// 4. Generate unique StudentID (retry up to 5 times on collision)
	var studentID string
	for i := 0; i < 5; i++ {
		studentID, err = generateStudentID()
		if err != nil {
			return nil, err
		}
		var count int64
		s.db.Model(&User{}).Where("student_id = ?", studentID).Count(&count)
		if count == 0 {
			break
		}
		if i == 4 {
			return nil, errors.New("failed to generate unique student ID")
		}
	}

	// 5. Generate unique Nickname (retry up to 5 times on collision)
	var nickname string
	for i := 0; i < 5; i++ {
		nickname, err = generateNickname()
		if err != nil {
			return nil, err
		}
		var count int64
		s.db.Model(&User{}).Where("nickname = ?", nickname).Count(&count)
		if count == 0 {
			break
		}
		if i == 4 {
			return nil, errors.New("failed to generate unique nickname")
		}
	}

	// 6. Create User
	user := User{
		StudentID:      studentID,
		Nickname:       nickname,
		Email:          req.Email,
		PasswordHash:   string(hashed),
		FirstName:      req.FirstName,
		LastName:       req.LastName,
		NIC:            req.NIC,
		WhatsappNumber: req.WhatsappNumber,
		Role:           "student",
		Stream:         req.Stream,
		Medium:         req.Medium,
	}

	if err := s.db.Create(&user).Error; err != nil {
		return nil, err
	}

	return &user, nil
}

// ---------------------------------------------------------------------------
// Update Student (profile completion)
// ---------------------------------------------------------------------------

// UpdateStudent updates a student's profile with additional data (only non-empty fields)
func (s *Service) UpdateStudent(userID uint, dto UpdateStudentDTO) error {
	updates := map[string]interface{}{}

	if dto.FirstName != "" {
		updates["first_name"] = dto.FirstName
	}
	if dto.LastName != "" {
		updates["last_name"] = dto.LastName
	}
	if dto.WhatsappNumber != "" {
		updates["whatsapp_number"] = dto.WhatsappNumber
	}
	if dto.Stream != "" {
		updates["stream"] = dto.Stream
	}
	if dto.Medium != "" {
		updates["medium"] = dto.Medium
	}

	if dto.Phone != "" {
		updates["phone"] = dto.Phone
	}
	if dto.District != "" {
		updates["district"] = dto.District
	}
	if dto.School != "" {
		updates["school"] = dto.School
	}
	if dto.City != "" {
		updates["city"] = dto.City
	}
	if dto.ALYear != "" {
		updates["al_year"] = dto.ALYear
	}
	if dto.ALAttempt != "" {
		updates["al_attempt"] = dto.ALAttempt
	}
	if dto.DateOfBirth != "" {
		updates["date_of_birth"] = dto.DateOfBirth
	}
	if dto.Gender != "" {
		updates["gender"] = dto.Gender
	}
	if dto.GuardianPhone != "" {
		updates["guardian_phone"] = dto.GuardianPhone
	}
	if dto.RemovePicture {
		updates["picture"] = ""
		updates["pending_picture"] = ""
		updates["picture_status"] = ""
	} else if dto.Picture != "" {
		// User-uploaded profile pictures require platform admin approval before going live
		updates["pending_picture"] = dto.Picture
		updates["picture_status"] = "pending"
	}

	if dto.NIC != "" {
		normalized := normalizeNIC(dto.NIC)
		var current User
		if err := s.db.Select("id, nic").Where("id = ?", userID).First(&current).Error; err != nil {
			return err
		}
		if !strings.EqualFold(current.NIC, normalized) {
			if !isPlaceholderNIC(current.NIC) {
				return errors.New("NIC cannot be changed once set")
			}
			if !sriLankanNICRe.MatchString(normalized) {
				return errors.New("invalid Sri Lankan NIC format (use 9 digits followed by V/X or 12 digits)")
			}
			var count int64
			if err := s.db.Model(&User{}).Where("nic = ? AND id != ?", normalized, userID).Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				return ErrNICAlreadyExists
			}
			updates["nic"] = normalized
		}
	}

	if len(updates) == 0 {
		return errors.New("no fields to update")
	}

	return s.db.Model(&User{}).Where("id = ?", userID).Updates(updates).Error
}

// ---------------------------------------------------------------------------
// Login (accepts Nickname, Email, or NIC)
// ---------------------------------------------------------------------------

func (s *Service) Login(identifier, password string) (string, *User, error) {
	var user User

	// 1. Find user by student_id, nickname, email, or NIC
	err := s.db.Where("student_id = ? OR nickname = ? OR email = ? OR nic = ?", identifier, identifier, identifier, identifier).First(&user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil, errors.New("invalid credentials")
		}
		return "", nil, err
	}

	// 2. Verify the Password
	err = bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password))
	if err != nil {
		return "", nil, errors.New("invalid credentials")
	}

	// 3. Generate the JWT Token
	token, err := s.generateJWT(user)
	if err != nil {
		return "", nil, errors.New("failed to generate authentication token")
	}

	return token, &user, nil
}

// ---------------------------------------------------------------------------
// JWT Generation
// ---------------------------------------------------------------------------

// generateJWT creates a token with both internal ID and public student_id/nickname
func (s *Service) generateJWT(user User) (string, error) {
	claims := jwt.MapClaims{
		"sub":        user.ID,        // Internal numeric PK (for DB queries)
		"student_id": user.StudentID, // Public platform ID (for API responses)
		"nickname":   user.Nickname,  // Cartoon display name
		"role":       user.Role,
		"medium":     user.Medium,
		"stream":     user.Stream,
		"exp":        time.Now().Add(time.Hour * 24).Unix(),
		"iat":        time.Now().Unix(),
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)

	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		return "", errors.New("JWT_SECRET environment variable is missing")
	}

	return token.SignedString([]byte(secret))
}

// TokenForUser issues a new token built from the given (freshly loaded) user
// row, with the same claims and 24-hour expiry as login.
func (s *Service) TokenForUser(user User) (string, error) {
	token, err := s.generateJWT(user)
	if err != nil {
		return "", errors.New("failed to generate authentication token")
	}
	return token, nil
}

// ---------------------------------------------------------------------------
// Webhook Registration (Google Sheets sync)
// ---------------------------------------------------------------------------

// ProcessWebhookRegistration handles the "Upsert" logic for webhook-synced users
func (s *Service) ProcessWebhookRegistration(data WebhookPayload) error {
	var user User

	// 1. Check if user already exists by Email
	result := s.db.Where("email = ?", data.Email).First(&user)

	// 2. Prepare the Default Password (NIC)
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(data.NIC), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	// Safety fallback: if no role is provided, default to student
	assignedRole := data.Role
	if assignedRole == "" {
		assignedRole = "student"
	}

	switch result.Error {
	case nil:
		// --- UPDATE EXISTING USER ---
		user.FirstName = data.FirstName
		user.LastName = data.LastName
		user.NIC = data.NIC
		user.WhatsappNumber = data.WhatsappNumber
		user.School = data.School
		user.District = data.District
		user.Stream = data.Stream
		user.Medium = data.Medium
		user.ALYear = data.ALYear
		user.ALAttempt = data.ALAttempt
		user.Role = assignedRole

		return s.db.Save(&user).Error

	case gorm.ErrRecordNotFound:
		// --- CREATE NEW USER ---
		// Auto-generate StudentID and Nickname for webhook-created users
		studentID, err := generateStudentID()
		if err != nil {
			return err
		}
		nickname, err := generateNickname()
		if err != nil {
			return err
		}

		newUser := User{
			StudentID:      studentID,
			Nickname:       nickname,
			Email:          data.Email,
			PasswordHash:   string(hashedPassword), // Default Password = NIC
			Role:           assignedRole,
			FirstName:      data.FirstName,
			LastName:       data.LastName,
			NIC:            data.NIC,
			WhatsappNumber: data.WhatsappNumber,
			School:         data.School,
			District:       data.District,
			Stream:         data.Stream,
			Medium:         data.Medium,
			ALYear:         data.ALYear,
			ALAttempt:      data.ALAttempt,
		}
		return s.db.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "nic"}},
			DoUpdates: clause.AssignmentColumns([]string{
				"email", "first_name", "last_name", "whatsapp_number",
				"school", "district", "stream", "medium",
				"al_year", "al_attempt", "role", "updated_at",
			}),
		}).Create(&newUser).Error
	}

	return result.Error
}

// ---------------------------------------------------------------------------
// NIC & Profile Lookups
// ---------------------------------------------------------------------------

// CheckNICExists queries the database to see if the NIC is already registered
func (s *Service) CheckNICExists(nic string) (bool, error) {
	var count int64
	err := s.db.Model(&User{}).Where("nic = ?", nic).Count(&count).Error
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// GetUserByNIC fetches the user by NIC
func (s *Service) GetUserByNIC(nic string) (*User, error) {
	var user User
	err := s.db.Where("nic = ?", nic).First(&user).Error
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// GetUserByID fetches the user by their numeric primary key
func (s *Service) GetUserByID(id uint) (*User, error) {
	var user User
	err := s.db.Where("id = ?", id).First(&user).Error
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// GetUserByStudentID fetches the user by their platform student ID
func (s *Service) GetUserByStudentID(studentID string) (*User, error) {
	var user User
	err := s.db.Where("student_id = ?", studentID).First(&user).Error
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// VerifyPasswordByNIC checks if the provided password matches the user's hash
func (s *Service) VerifyPasswordByNIC(nic, password string) (bool, error) {
	var user User

	err := s.db.Where("nic = ?", nic).First(&user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}

	err = bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password))
	if err != nil {
		return false, nil
	}

	return true, nil
}

// ---------------------------------------------------------------------------
// SSO Tickets (B2B Single Sign-On)
// ---------------------------------------------------------------------------

// GenerateSSOTicket creates a 60-second secure ticket for a user
func (s *Service) GenerateSSOTicket(studentID string) (string, error) {
	// 1. Generate a 32-byte secure random string
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	ticketStr := fmt.Sprintf("%x", bytes)

	// 2. Save it to the database with a 60-second lifespan
	ticket := SSOTicket{
		Ticket:    ticketStr,
		StudentID: studentID,
		ExpiresAt: time.Now().Add(60 * time.Second),
	}

	if err := s.db.Create(&ticket).Error; err != nil {
		return "", err
	}

	return ticketStr, nil
}

// ConsumeSSOTicket verifies the ticket, deletes it, and returns the User
func (s *Service) ConsumeSSOTicket(ticketStr string) (*User, error) {
	var ticket SSOTicket
	var user User

	err := s.db.Transaction(func(tx *gorm.DB) error {
		// Find the ticket
		if err := tx.Where("ticket = ?", ticketStr).First(&ticket).Error; err != nil {
			return errors.New("invalid or expired ticket")
		}

		// Check expiration
		if time.Now().After(ticket.ExpiresAt) {
			tx.Delete(&ticket)
			return errors.New("ticket has expired")
		}

		// Fetch the actual user associated with this StudentID
		if err := tx.Where("student_id = ?", ticket.StudentID).First(&user).Error; err != nil {
			return errors.New("user not found")
		}

		// IMPORTANT: Delete the ticket immediately so it can never be reused
		if err := tx.Delete(&ticket).Error; err != nil {
			return err
		}

		return nil
	})

	if err != nil {
		return nil, err
	}

	return &user, nil
}

// GoogleLogin validates a Google ID token, creates or updates a user, and returns a JWT token.
func (s *Service) GoogleLogin(ctx context.Context, idToken string) (string, *User, error) {
	clientID := os.Getenv("GOOGLE_CLIENT_ID")
	if clientID == "" {
		return "", nil, errors.New("GOOGLE_CLIENT_ID environment variable is missing")
	}

	payload, err := idtoken.Validate(ctx, idToken, clientID)
	if err != nil {
		return "", nil, errors.New("invalid Google ID token")
	}

	email, _ := payload.Claims["email"].(string)
	if email == "" {
		return "", nil, errors.New("Google ID token missing email claim")
	}

	givenName, _ := payload.Claims["given_name"].(string)
	familyName, _ := payload.Claims["family_name"].(string)
	picture, _ := payload.Claims["picture"].(string)
	googleID := payload.Subject

	firstName := givenName
	if firstName == "" {
		firstName = email
	}
	if familyName == "" {
		familyName = "Student"
	}

	var user User
	err = s.db.Where("email = ? OR google_id = ?", email, googleID).First(&user).Error
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			log.Printf("❌ Database query error during Google login: %v", err)
			return "", nil, err
		}

		studentID, err := generateStudentID()
		if err != nil {
			return "", nil, err
		}

		nickname, err := generateNickname()
		if err != nil {
			return "", nil, err
		}

		// Deterministic unique pseudo-NIC within 20 chars to respect PostgreSQL VARCHAR(20) constraint
		hasher := sha256.New()
		hasher.Write([]byte(googleID))
		nicHash := hex.EncodeToString(hasher.Sum(nil))[:18]
		nic := fmt.Sprintf("G-%s", nicHash)

		user = User{
			StudentID:      studentID,
			Nickname:       nickname,
			Email:          email,
			PasswordHash:   "OAUTH_GOOGLE",
			FirstName:      firstName,
			LastName:       familyName,
			NIC:            nic,
			WhatsappNumber: "N/A",
			Role:           "student",
			Stream:         "N/A",
			Medium:         "N/A",
			Picture:        picture,
			GoogleID:       googleID,
		}
		if err := s.db.Create(&user).Error; err != nil {
			log.Printf("❌ Failed to create Google user '%s': %v", email, err)
			return "", nil, fmt.Errorf("failed to create user account: %w", err)
		}
	} else {
		updates := map[string]interface{}{}
		if user.GoogleID == "" {
			updates["google_id"] = googleID
		}
		if picture != "" && user.Picture == "" {
			updates["picture"] = picture
		}
		if user.FirstName == "" && firstName != "" {
			updates["first_name"] = firstName
		}
		if user.LastName == "" && familyName != "" {
			updates["last_name"] = familyName
		}
		if len(updates) > 0 {
			if err := s.db.Model(&user).Updates(updates).Error; err != nil {
				log.Printf("❌ Failed to update Google user '%s': %v", email, err)
				return "", nil, err
			}
			if err := s.db.First(&user, user.ID).Error; err != nil {
				return "", nil, err
			}
		}
	}

	token, err := s.generateJWT(user)
	if err != nil {
		log.Printf("❌ Failed to generate JWT for user '%s': %v", user.Email, err)
		return "", nil, errors.New("failed to generate authentication token")
	}

	return token, &user, nil
}

// ---------------------------------------------------------------------------
// Forgot Password / Email Reset Flow
// ---------------------------------------------------------------------------

func hashResetToken(rawToken string) string {
	sum := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(sum[:])
}

// RequestPasswordReset generates a single-use 15-minute reset token and emails the reset link.
// If the email is not registered, it returns nil to prevent account enumeration.
func (s *Service) RequestPasswordReset(userEmail string) error {
	normalized := strings.TrimSpace(strings.ToLower(userEmail))
	if normalized == "" {
		return errors.New("email is required")
	}

	var user User
	if err := s.db.Where("LOWER(email) = ?", normalized).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}

	rawBytes := make([]byte, 32)
	if _, err := rand.Read(rawBytes); err != nil {
		return fmt.Errorf("failed to generate reset token: %w", err)
	}
	rawToken := hex.EncodeToString(rawBytes)
	tokenHash := hashResetToken(rawToken)

	err := s.db.Transaction(func(tx *gorm.DB) error {
		// Invalidate any previous unused reset tokens for this user
		if err := tx.Model(&PasswordResetToken{}).
			Where("user_id = ? AND used = ?", user.ID, false).
			Update("used", true).Error; err != nil {
			return err
		}

		record := PasswordResetToken{
			UserID:    user.ID,
			TokenHash: tokenHash,
			ExpiresAt: time.Now().Add(15 * time.Minute),
			Used:      false,
		}
		return tx.Create(&record).Error
	})
	if err != nil {
		return fmt.Errorf("failed to store reset token: %w", err)
	}

	frontendURL := strings.TrimRight(strings.TrimSpace(os.Getenv("FRONTEND_URL")), "/")
	if frontendURL == "" {
		frontendURL = "http://localhost:5173"
	}
	resetLink := fmt.Sprintf("%s/reset-password?token=%s", frontendURL, rawToken)

	if err := email.SendPasswordResetEmail(user.Email, user.FirstName, resetLink); err != nil {
		return fmt.Errorf("failed to send reset email: %w", err)
	}
	return nil
}

// VerifyPasswordResetToken checks if a reset token is valid, unused, and not expired.
func (s *Service) VerifyPasswordResetToken(rawToken string) error {
	trimmed := strings.TrimSpace(rawToken)
	if trimmed == "" {
		return errors.New("reset token is required")
	}

	var record PasswordResetToken
	err := s.db.Where("token_hash = ? AND used = ? AND expires_at > ?", hashResetToken(trimmed), false, time.Now()).
		First(&record).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("invalid or expired reset token")
		}
		return err
	}
	return nil
}

// ResetPassword validates the reset token, updates the user's password hash, and marks the token used.
func (s *Service) ResetPassword(rawToken, newPassword string) error {
	trimmed := strings.TrimSpace(rawToken)
	if trimmed == "" {
		return errors.New("reset token is required")
	}
	if len(newPassword) < 6 {
		return errors.New("new password must be at least 6 characters")
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("failed to hash new password: %w", err)
	}

	return s.db.Transaction(func(tx *gorm.DB) error {
		var record PasswordResetToken
		if err := tx.Where("token_hash = ? AND used = ? AND expires_at > ?", hashResetToken(trimmed), false, time.Now()).
			First(&record).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("invalid or expired reset token")
			}
			return err
		}

		if err := tx.Model(&User{}).Where("id = ?", record.UserID).
			Update("password_hash", string(hashedPassword)).Error; err != nil {
			return err
		}

		return tx.Model(&record).Update("used", true).Error
	})
}
