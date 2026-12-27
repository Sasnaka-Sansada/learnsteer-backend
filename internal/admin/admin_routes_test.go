package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/auth"
)

// Recognisable values for every field that must never leave the admin API.
var sensitiveSeed = map[string]string{
	"nic":             "NIC-SENTINEL-199912345678",
	"whatsapp_number": "WA-SENTINEL-0770001111",
	"phone":           "PH-SENTINEL-0710002222",
	"guardian_phone":  "GP-SENTINEL-0720003333",
	"date_of_birth":   "DOB-SENTINEL-2004-02-29",
	"gender":          "GENDER-SENTINEL",
	"google_id":       "GID-SENTINEL-1234567890",
	"pending_picture": "PENDING-SENTINEL.png",
	"role":            "ROLE-SENTINEL",
}

var forbiddenKeys = []string{"nic", "whatsapp_number", "phone", "guardian_phone", "date_of_birth", "gender",
	"google_id", "pending_picture", "role", "password_hash", "PasswordHash", "updated_at"}

var allowedProfileKeys = []string{"id", "student_id", "nickname", "first_name", "last_name", "email", "stream",
	"medium", "al_year", "al_attempt", "district", "school", "city", "picture", "picture_status", "day_streak", "xp",
	"island_rank", "created_at", "last_active_at"}

// realRouter mounts the production routes exactly as main.go does, under /api/v1.
func realRouter(h *Handler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h.RegisterRoutes(r.Group("/api/v1"))
	return r
}

func seedSensitiveUser(t *testing.T, h *Handler) auth.User {
	t.Helper()
	now := time.Now()
	u := auth.User{
		StudentID: "LS-ROUTE-1", Nickname: "RouteNick", Email: "route@example.com",
		FirstName: "Route", LastName: "Student", Stream: "Maths", Medium: "English",
		NIC: sensitiveSeed["nic"], WhatsappNumber: sensitiveSeed["whatsapp_number"],
		Phone: sensitiveSeed["phone"], GuardianPhone: sensitiveSeed["guardian_phone"],
		DateOfBirth: sensitiveSeed["date_of_birth"], Gender: sensitiveSeed["gender"],
		GoogleID: sensitiveSeed["google_id"], PendingPicture: sensitiveSeed["pending_picture"],
		Role: sensitiveSeed["role"], PasswordHash: "HASH-SENTINEL", LastActiveAt: &now,
	}
	if err := h.db.Create(&u).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	return u
}

// call sends a GET with an admin token for role ("" = no token). The username is never
// "admin", because the middleware turns that username into super_admin.
func call(t *testing.T, r *gin.Engine, path, role string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if role != "" {
		tok, err := issueAdminToken("route-test-"+role, role)
		if err != nil {
			t.Fatalf("issue token: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestRealStudentRoutesAccess(t *testing.T) {
	h := newTestHandler(t)
	u := seedSensitiveUser(t, h)
	r := realRouter(h)
	paths := []string{"/api/v1/admin/users", fmt.Sprintf("/api/v1/admin/users/%d", u.ID)}

	for _, p := range paths {
		if w := call(t, r, p, ""); w.Code != http.StatusUnauthorized {
			t.Errorf("%s without token: got %d, want 401", p, w.Code)
		}
		for _, role := range []string{"admin", "developer", "data_analyst", "academic_team"} {
			if w := call(t, r, p, role); w.Code != http.StatusForbidden {
				t.Errorf("%s as %s: got %d, want 403", p, role, w.Code)
			}
		}
		if w := call(t, r, p, "super_admin"); w.Code != http.StatusOK {
			t.Errorf("%s as super_admin: got %d, want 200: %s", p, w.Code, w.Body.String())
		}
	}

	// Saved override from before "students" existed: still refused.
	if err := h.db.Create(&AdminRolePermission{Role: "data_analyst", FeaturesJSON: `["overview","data_analysis"]`}).Error; err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		if w := call(t, r, p, "data_analyst"); w.Code != http.StatusForbidden {
			t.Errorf("%s as data_analyst with old override: got %d, want 403", p, w.Code)
		}
	}

	// Super admin ticks "students" for the role: now allowed.
	if err := h.db.Save(&AdminRolePermission{Role: "data_analyst", FeaturesJSON: `["overview","data_analysis","students"]`}).Error; err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		if w := call(t, r, p, "data_analyst"); w.Code != http.StatusOK {
			t.Errorf("%s as data_analyst with students ticked: got %d, want 200", p, w.Code)
		}
	}
}

func assertNoSensitiveData(t *testing.T, label, body string) {
	t.Helper()
	for field, v := range sensitiveSeed {
		if strings.Contains(body, v) {
			t.Errorf("%s: body contains seeded %s value %q", label, field, v)
		}
	}
	if strings.Contains(body, "HASH-SENTINEL") {
		t.Errorf("%s: body contains the password hash", label)
	}
	for _, k := range forbiddenKeys {
		if strings.Contains(body, `"`+k+`":`) {
			t.Errorf("%s: body contains forbidden key %q", label, k)
		}
	}
}

func TestRealUserDetailResponseIsTrimmed(t *testing.T) {
	h := newTestHandler(t)
	u := seedSensitiveUser(t, h)
	w := call(t, realRouter(h), fmt.Sprintf("/api/v1/admin/users/%d", u.ID), "super_admin")
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body.String())
	}
	body := w.Body.String()

	var resp struct {
		Data struct {
			Profile  map[string]any `json:"profile"`
			Progress map[string]any `json:"progress"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	// The "progress" block legitimately has no profile fields; check the forbidden keys
	// over the whole body, and the exact key set on profile.
	assertNoSensitiveData(t, "detail", body)

	if len(resp.Data.Profile) != len(allowedProfileKeys) {
		t.Errorf("profile has %d keys, want exactly %d: %v", len(resp.Data.Profile), len(allowedProfileKeys), resp.Data.Profile)
	}
	for _, k := range allowedProfileKeys {
		if _, ok := resp.Data.Profile[k]; !ok {
			t.Errorf("profile misses allowed key %q", k)
		}
	}
	if resp.Data.Profile["student_id"] != "LS-ROUTE-1" {
		t.Errorf("profile is not the seeded user: %v", resp.Data.Profile)
	}
}

func TestRealUserListResponseIsTrimmed(t *testing.T) {
	h := newTestHandler(t)
	seedSensitiveUser(t, h)
	w := call(t, realRouter(h), "/api/v1/admin/users", "super_admin")
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "LS-ROUTE-1") {
		t.Fatalf("list does not contain the seeded user: %s", body)
	}
	assertNoSensitiveData(t, "list", body)
}
