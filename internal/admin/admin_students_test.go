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
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/sasnaka-learnsteer/ss-quiz-platform-backend/internal/auth"
)

func newTestHandler(t *testing.T) *Handler {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&AdminRolePermission{}, &auth.User{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for _, stmt := range []string{
		`CREATE TABLE submissions (id INTEGER PRIMARY KEY, user_id INTEGER, quiz_id INTEGER, score INTEGER, created_at DATETIME)`,
		`CREATE TABLE user_lesson_progress (id INTEGER PRIMARY KEY, user_id INTEGER, is_completed BOOLEAN)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	return NewHandler(db)
}

// studentsRouter mounts a route behind requireFeature("students") with the given admin role.
func studentsRouter(h *Handler, role string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/users", func(c *gin.Context) {
		c.Set("admin_role", role)
		c.Next()
	}, h.requireFeature("students"), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"success": true})
	})
	return r
}

func statusFor(t *testing.T, h *Handler, role string) int {
	t.Helper()
	w := httptest.NewRecorder()
	studentsRouter(h, role).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/users", nil))
	return w.Code
}

func TestStudentsFeatureDefaults(t *testing.T) {
	h := newTestHandler(t)

	if got := statusFor(t, h, "super_admin"); got != http.StatusOK {
		t.Fatalf("super_admin: got %d, want 200", got)
	}
	for _, role := range []string{"admin", "developer", "data_analyst", "academic_team", "", "unknown"} {
		if got := statusFor(t, h, role); got != http.StatusForbidden {
			t.Errorf("role %q without saved override: got %d, want 403", role, got)
		}
	}
}

func TestStudentsFeatureSavedOverride(t *testing.T) {
	h := newTestHandler(t)

	// A saved override from before the "students" feature existed must not grant access.
	if err := h.db.Create(&AdminRolePermission{Role: "admin", FeaturesJSON: `["overview","onboarding","photo_approvals","invite_codes"]`}).Error; err != nil {
		t.Fatal(err)
	}
	if got := statusFor(t, h, "admin"); got != http.StatusForbidden {
		t.Fatalf("admin with old override: got %d, want 403", got)
	}

	// Ticking "students" for a role grants it.
	if err := h.db.Save(&AdminRolePermission{Role: "admin", FeaturesJSON: `["overview","students"]`}).Error; err != nil {
		t.Fatal(err)
	}
	if got := statusFor(t, h, "admin"); got != http.StatusOK {
		t.Fatalf("admin with students ticked: got %d, want 200", got)
	}
}

func TestUpdateRolePermissionsAcceptsStudents(t *testing.T) {
	h := newTestHandler(t)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	asSuper := func(c *gin.Context) { c.Set("admin_role", "super_admin"); c.Next() }
	r.PUT("/role-permissions", asSuper, h.UpdateRolePermissions)
	r.GET("/role-permissions", asSuper, h.GetRolePermissions)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/role-permissions",
		jsonBody(`{"role":"academic_team","features":["overview","students"]}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT: got %d: %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/role-permissions", nil))
	var resp struct {
		Features []string            `json:"features"`
		Data     map[string][]string `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !contains(resp.Features, "students") {
		t.Errorf("features list misses students: %v", resp.Features)
	}
	if !contains(resp.Data["academic_team"], "students") {
		t.Errorf("academic_team should have students after PUT: %v", resp.Data["academic_team"])
	}
	if contains(resp.Data["admin"], "students") {
		t.Errorf("admin should not have students by default: %v", resp.Data["admin"])
	}
	if !contains(resp.Data["super_admin"], "students") {
		t.Errorf("super_admin should have students: %v", resp.Data["super_admin"])
	}
}

func TestStudentProfileViewHasNoSensitiveFields(t *testing.T) {
	now := time.Now()
	u := auth.User{
		ID: 7, StudentID: "LS-1", Nickname: "BravePanda42", Email: "s@example.com",
		FirstName: "A", LastName: "B", NIC: "200012345678", WhatsappNumber: "0770000000",
		Phone: "0710000000", GuardianPhone: "0720000000", DateOfBirth: "2005-01-01",
		Gender: "F", GoogleID: "g-123", PendingPicture: "p.png", Role: "student",
		PasswordHash: "hash", Picture: "a.png", PictureStatus: "approved", LastActiveAt: &now,
	}
	raw, err := json.Marshal(studentProfileView(u))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}

	allowed := []string{"id", "student_id", "nickname", "first_name", "last_name", "email", "stream", "medium",
		"al_year", "al_attempt", "district", "school", "city", "picture", "picture_status", "day_streak", "xp",
		"island_rank", "created_at", "last_active_at"}
	for _, k := range allowed {
		if _, ok := got[k]; !ok {
			t.Errorf("missing allowed key %q", k)
		}
	}
	if len(got) != len(allowed) {
		t.Errorf("got %d keys, want exactly %d: %v", len(got), len(allowed), got)
	}
	for _, k := range []string{"nic", "whatsapp_number", "phone", "guardian_phone", "date_of_birth", "gender",
		"google_id", "pending_picture", "role", "password_hash", "PasswordHash", "updated_at"} {
		if _, ok := got[k]; ok {
			t.Errorf("forbidden key %q present", k)
		}
	}
	for _, v := range []string{"200012345678", "0770000000", "0710000000", "0720000000", "g-123", "hash"} {
		if strings.Contains(string(raw), v) {
			t.Errorf("forbidden value %q present in %s", v, raw)
		}
	}
}

func TestListUsersSearchIsLiteralAndPages(t *testing.T) {
	h := newTestHandler(t)
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	names := []string{"ann_a", "annxa", "bob%", "carl"}
	for i, n := range names {
		u := auth.User{
			StudentID: fmt.Sprintf("LS-%d", i), Nickname: fmt.Sprintf("Nick%d", i),
			Email: fmt.Sprintf("u%d@example.com", i), FirstName: n, LastName: "x",
			NIC: fmt.Sprintf("NIC%d", i), WhatsappNumber: "0", Stream: "Maths", Medium: "English",
			CreatedAt: base.Add(time.Duration(i) * time.Hour),
		}
		if err := h.db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/users", h.ListUsers)
	list := func(q string) []map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/users?"+q, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s: got %d: %s", q, w.Code, w.Body.String())
		}
		var resp struct {
			Data []map[string]any `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp.Data
	}

	if got := list("search=ann_"); len(got) != 1 || got[0]["first_name"] != "ann_a" {
		t.Errorf("search ann_ should match only ann_a literally, got %v", got)
	}
	if got := list("search=%25"); len(got) != 1 || got[0]["first_name"] != "bob%" {
		t.Errorf("search %% should match only bob%%, got %v", got)
	}

	page1 := list("limit=2")
	page2 := list("limit=2&offset=2")
	if len(page1) != 2 || len(page2) != 2 || page1[0]["first_name"] != "carl" || page2[1]["first_name"] != "ann_a" {
		t.Errorf("paging wrong: page1=%v page2=%v", page1, page2)
	}
	if got := list("limit=2&offset=abc"); len(got) != 2 || got[0]["first_name"] != "carl" {
		t.Errorf("invalid offset should be ignored, got %v", got)
	}
	if got := list("offset=100001"); len(got) != 4 {
		t.Errorf("offset above max should be ignored, got %d rows", len(got))
	}

	for _, row := range list("") {
		for _, k := range []string{"nic", "whatsapp_number", "phone", "guardian_phone", "date_of_birth", "google_id"} {
			if _, ok := row[k]; ok {
				t.Errorf("list row has forbidden key %q", k)
			}
		}
	}
}

func TestListUsersScanErrorReturns500(t *testing.T) {
	h := newTestHandler(t)
	if err := h.db.Create(&auth.User{StudentID: "LS-1", Nickname: "N1", Email: "a@example.com", FirstName: "a",
		LastName: "b", NIC: "1", WhatsappNumber: "0", Stream: "s", Medium: "m"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := h.db.Exec(`DROP TABLE submissions`).Error; err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/users", h.ListUsers)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/users", nil))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("got %d, want 500: %s", w.Code, w.Body.String())
	}
}

func TestEscapeLike(t *testing.T) {
	cases := map[string]string{
		"plain": "plain",
		"a_b":   `a\_b`,
		"50%":   `50\%`,
		`a\b`:   `a\\b`,
		`\%_`:   `\\\%\_`,
	}
	for in, want := range cases {
		if got := escapeLike(in); got != want {
			t.Errorf("escapeLike(%q) = %q, want %q", in, got, want)
		}
	}
}

func jsonBody(s string) *strings.Reader { return strings.NewReader(s) }

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
