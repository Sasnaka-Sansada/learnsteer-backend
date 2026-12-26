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
	"github.com/golang-jwt/jwt/v5"
	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/middleware"
	"gorm.io/gorm"
)

const profileTokenTestSecret = "test-profile-token-secret"

type profileTokenEnv struct {
	db     *gorm.DB
	svc    *Service
	router *gin.Engine
}

func newProfileTokenEnv(t *testing.T, dbName string) *profileTokenEnv {
	t.Helper()
	prev, had := os.LookupEnv("JWT_SECRET")
	os.Setenv("JWT_SECRET", profileTokenTestSecret)
	t.Cleanup(func() {
		if had {
			os.Setenv("JWT_SECRET", prev)
		} else {
			os.Unsetenv("JWT_SECRET")
		}
		middleware.SetTokenRevocationChecker(nil)
	})

	db, err := gorm.Open(sqlite.Open("file:"+dbName+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&User{}, &SSOTicket{}, &UserSession{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	svc := NewService(db)
	middleware.SetTokenRevocationChecker(svc.IsTokenRevoked)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	NewHandler(svc).RegisterRoutes(r.Group("/api/v1"))
	return &profileTokenEnv{db: db, svc: svc, router: r}
}

func (e *profileTokenEnv) seedStudent(t *testing.T, email, nic string) *User {
	t.Helper()
	u, err := e.svc.CreateStudent(CreateStudentDTO{
		FirstName:      "Test",
		LastName:       "Student",
		Email:          email,
		Password:       "secret123",
		NIC:            nic,
		WhatsappNumber: "0771234567",
		Stream:         "N/A",
		Medium:         "N/A",
	})
	if err != nil {
		t.Fatalf("CreateStudent: %v", err)
	}
	return u
}

func (e *profileTokenEnv) login(t *testing.T, email string) string {
	t.Helper()
	body, _ := json.Marshal(LoginRequest{Identifier: email, Password: "secret123"})
	w := e.do(t, "POST", "/api/v1/auth/login", "", body)
	if w.Code != http.StatusOK {
		t.Fatalf("login: %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Token == "" {
		t.Fatalf("login token: %v", err)
	}
	return resp.Token
}

func (e *profileTokenEnv) do(t *testing.T, method, path, token string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req, _ := http.NewRequest(method, path, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

func parseTestToken(t *testing.T, raw string) jwt.MapClaims {
	t.Helper()
	tok, err := jwt.Parse(raw, func(*jwt.Token) (interface{}, error) {
		return []byte(profileTokenTestSecret), nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))
	if err != nil || !tok.Valid {
		t.Fatalf("token does not verify: %v", err)
	}
	return tok.Claims.(jwt.MapClaims)
}

func TestProfileUpdateReturnsFreshToken(t *testing.T) {
	for _, path := range []string{"/api/v1/auth/profile", "/api/v1/auth/update-student"} {
		t.Run(path, func(t *testing.T) {
			env := newProfileTokenEnv(t, "profile_token_fresh_"+map[string]string{
				"/api/v1/auth/profile": "profile", "/api/v1/auth/update-student": "update"}[path])
			user := env.seedStudent(t, "fresh@example.com", "200011111111")
			oldToken := env.login(t, user.Email)

			oldClaims := parseTestToken(t, oldToken)
			if oldClaims["stream"] != "N/A" || oldClaims["medium"] != "N/A" {
				t.Fatalf("seed token should say N/A: %v", oldClaims)
			}

			body, _ := json.Marshal(map[string]string{"stream": "Bio Science", "medium": "English"})
			w := env.do(t, "PUT", path, oldToken, body)
			if w.Code != http.StatusOK {
				t.Fatalf("update: %d %s", w.Code, w.Body.String())
			}

			var resp map[string]interface{}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode: %v", err)
			}
			// Old fields unchanged.
			if resp["success"] != true || resp["message"] != "Profile updated successfully" {
				t.Fatalf("old fields changed: %v", resp)
			}
			if resp["type"] != "Bearer" {
				t.Fatalf("type: %v", resp["type"])
			}
			newToken, _ := resp["token"].(string)
			if newToken == "" || newToken == oldToken {
				t.Fatalf("expected a new token, got %q", newToken)
			}

			claims := parseTestToken(t, newToken)
			if claims["stream"] != "Bio Science" || claims["medium"] != "English" {
				t.Fatalf("claims not updated: %v", claims)
			}
			if uint(claims["sub"].(float64)) != user.ID || claims["student_id"] != user.StudentID ||
				claims["nickname"] != user.Nickname || claims["role"] != "student" {
				t.Fatalf("identity claims wrong: %v", claims)
			}
			if exp, iat := claims["exp"].(float64), claims["iat"].(float64); exp-iat != 24*60*60 {
				t.Fatalf("expiry should be 24h like login, got %v s", exp-iat)
			}
			// Same claim names as a login token.
			for k := range oldClaims {
				if _, ok := claims[k]; !ok {
					t.Fatalf("claim %q missing from new token", k)
				}
			}
			if len(claims) != len(oldClaims) {
				t.Fatalf("claim set differs: old %v new %v", oldClaims, claims)
			}

			u, _ := resp["user"].(map[string]interface{})
			if u["stream"] != "Bio Science" || u["medium"] != "English" || u["student_id"] != user.StudentID || u["role"] != "student" {
				t.Fatalf("user block wrong: %v", u)
			}

			// The new token has an active session row, like login.
			var sess UserSession
			if err := env.db.Where("token_hash = ?", HashToken(newToken)).First(&sess).Error; err != nil {
				t.Fatalf("no session for new token: %v", err)
			}
			if sess.Status != "active" || sess.LoginMethod != "profile_update" || sess.UserID != user.ID {
				t.Fatalf("session: %+v", sess)
			}

			// Both tokens work (old one is not revoked).
			for name, tk := range map[string]string{"new": newToken, "old": oldToken} {
				if w := env.do(t, "GET", "/api/v1/auth/me", tk, nil); w.Code != http.StatusOK {
					t.Fatalf("%s token on /me: %d", name, w.Code)
				}
			}
		})
	}
}

func TestProfileUpdateWithoutStreamOrMediumKeepsOldResponse(t *testing.T) {
	env := newProfileTokenEnv(t, "profile_token_nostream")
	user := env.seedStudent(t, "plain@example.com", "200022222222")
	token := env.login(t, user.Email)

	body, _ := json.Marshal(map[string]string{"city": "Kandy"})
	w := env.do(t, "PUT", "/api/v1/auth/profile", token, body)
	if w.Code != http.StatusOK {
		t.Fatalf("update: %d %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if len(resp) != 2 || resp["success"] != true || resp["message"] != "Profile updated successfully" {
		t.Fatalf("response should be exactly the old two fields, got %v", resp)
	}
}

func TestProfileUpdateOnlyChangesTheCaller(t *testing.T) {
	env := newProfileTokenEnv(t, "profile_token_owner")
	caller := env.seedStudent(t, "caller@example.com", "200033333333")
	other := env.seedStudent(t, "other@example.com", "200044444444")
	token := env.login(t, caller.Email)

	// Body tries to point at another user and to raise the role.
	body, _ := json.Marshal(map[string]interface{}{
		"id": other.ID, "user_id": other.ID, "sub": other.ID, "student_id": other.StudentID,
		"role": "admin", "stream": "Physical Science", "medium": "Tamil",
	})
	w := env.do(t, "PUT", "/api/v1/auth/profile", token, body)
	if w.Code != http.StatusOK {
		t.Fatalf("update: %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	claims := parseTestToken(t, resp.Token)
	if uint(claims["sub"].(float64)) != caller.ID || claims["role"] != "student" {
		t.Fatalf("token must stay the caller's, role student: %v", claims)
	}

	var gotCaller, gotOther User
	env.db.First(&gotCaller, caller.ID)
	env.db.First(&gotOther, other.ID)
	if gotCaller.Stream != "Physical Science" || gotCaller.Role != "student" {
		t.Fatalf("caller row: stream=%q role=%q", gotCaller.Stream, gotCaller.Role)
	}
	if gotOther.Stream != "N/A" || gotOther.Medium != "N/A" || gotOther.Role != "student" {
		t.Fatalf("other user's row changed: %+v", gotOther)
	}

	// An id in the URL is not a route: rejected, other row untouched.
	w = env.do(t, "PUT", "/api/v1/auth/profile/"+other.StudentID, token, body)
	if w.Code == http.StatusOK {
		t.Fatalf("PUT with an id in the URL must not succeed")
	}
	env.db.First(&gotOther, other.ID)
	if gotOther.Stream != "N/A" {
		t.Fatalf("other user's row changed via URL: %+v", gotOther)
	}

	// No token: rejected.
	if w := env.do(t, "PUT", "/api/v1/auth/profile", "", body); w.Code != http.StatusUnauthorized {
		t.Fatalf("no token: expected 401, got %d", w.Code)
	}
}

func (e *profileTokenEnv) sessionCount(t *testing.T, userID uint) int64 {
	t.Helper()
	var n int64
	if err := e.db.Model(&UserSession{}).Where("user_id = ?", userID).Count(&n).Error; err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	return n
}

// The exact response the endpoint gave before this feature existed.
const oldProfileUpdateBody = `{"message":"Profile updated successfully","success":true}`

// A token is issued only when the SAVED stream or medium changes, not merely
// because the fields were sent (the profile page sends both on every save).
func TestProfileUpdateTokenOnlyOnRealChange(t *testing.T) {
	type tc struct {
		name               string
		startStream        string
		startMedium        string
		body               map[string]string
		wantToken          bool
		wantStream, wantMd string
	}
	cases := []tc{
		{"same stream and medium sent again", "Bio Science", "English",
			map[string]string{"stream": "Bio Science", "medium": "English", "city": "Kandy", "first_name": "New"}, false, "Bio Science", "English"},
		{"only stream changed", "Bio Science", "English",
			map[string]string{"stream": "Physical Science", "medium": "English"}, true, "Physical Science", "English"},
		{"only medium changed", "Bio Science", "English",
			map[string]string{"stream": "Bio Science", "medium": "Sinhala"}, true, "Bio Science", "Sinhala"},
		{"both changed", "Bio Science", "English",
			map[string]string{"stream": "Commerce", "medium": "Tamil"}, true, "Commerce", "Tamil"},
		{"N/A to a real stream (new Google user)", "N/A", "N/A",
			map[string]string{"stream": "Bio Science"}, true, "Bio Science", "N/A"},
		{"stream sent as empty string, same medium", "Bio Science", "English",
			map[string]string{"stream": "", "medium": "English", "city": "Galle"}, false, "Bio Science", "English"},
		{"stream sent as empty string, medium changed", "Bio Science", "English",
			map[string]string{"stream": "", "medium": "Tamil"}, true, "Bio Science", "Tamil"},
	}
	routes := map[string]string{"profile": "/api/v1/auth/profile", "alias": "/api/v1/auth/update-student"}
	n := 0
	for rname, path := range routes {
		for _, c := range cases {
			n++
			t.Run(rname+"/"+c.name, func(t *testing.T) {
				env := newProfileTokenEnv(t, "profile_token_real_change_"+rname+"_"+string(rune('a'+n)))
				user := env.seedStudent(t, "change@example.com", "200055555555")
				if err := env.db.Model(&User{}).Where("id = ?", user.ID).
					Updates(map[string]interface{}{"stream": c.startStream, "medium": c.startMedium}).Error; err != nil {
					t.Fatalf("set start values: %v", err)
				}
				token := env.login(t, user.Email)
				sessionsBefore := env.sessionCount(t, user.ID)

				body, _ := json.Marshal(c.body)
				w := env.do(t, "PUT", path, token, body)
				if w.Code != http.StatusOK {
					t.Fatalf("update: %d %s", w.Code, w.Body.String())
				}
				var saved User
				env.db.First(&saved, user.ID)
				if saved.Stream != c.wantStream || saved.Medium != c.wantMd {
					t.Fatalf("saved stream/medium = %q/%q, want %q/%q", saved.Stream, saved.Medium, c.wantStream, c.wantMd)
				}
				sessionsAfter := env.sessionCount(t, user.ID)

				if !c.wantToken {
					if w.Body.String() != oldProfileUpdateBody {
						t.Fatalf("unchanged stream/medium must give the old response byte for byte, got %s", w.Body.String())
					}
					if sessionsAfter != sessionsBefore {
						t.Fatalf("no new session row expected: before %d after %d", sessionsBefore, sessionsAfter)
					}
					return
				}
				var resp struct {
					Success bool   `json:"success"`
					Message string `json:"message"`
					Token   string `json:"token"`
					Type    string `json:"type"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
					t.Fatalf("decode: %v", err)
				}
				if !resp.Success || resp.Message != "Profile updated successfully" || resp.Type != "Bearer" || resp.Token == "" || resp.Token == token {
					t.Fatalf("expected the old fields plus a new token, got %s", w.Body.String())
				}
				claims := parseTestToken(t, resp.Token)
				if claims["stream"] != c.wantStream || claims["medium"] != c.wantMd || uint(claims["sub"].(float64)) != user.ID || claims["role"] != "student" {
					t.Fatalf("claims wrong: %v", claims)
				}
				if sessionsAfter != sessionsBefore+1 {
					t.Fatalf("expected exactly one new session row: before %d after %d", sessionsBefore, sessionsAfter)
				}
			})
		}
	}
}
