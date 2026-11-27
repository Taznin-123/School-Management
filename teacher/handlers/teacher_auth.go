package handlers

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	"html/template"
	"school_management/teacher/Database"
)

type TeacherLogin struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type teacherSession struct {
	TeacherID int
	ExpiresAt time.Time
}

var (
	sessionMu sync.RWMutex
	sessions  = make(map[string]teacherSession)
)

const sessionDuration = 8 * time.Hour

func TeacherLoginHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Only POST allowed", http.StatusMethodNotAllowed)
		return
	}

	var teacher TeacherLogin

	if err := json.NewDecoder(r.Body).Decode(&teacher); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	teacher.Email = strings.TrimSpace(teacher.Email)

	if teacher.Email == "" || teacher.Password == "" {
		http.Error(w, "Email and password required", http.StatusBadRequest)
		return
	}

	var id int
	var name string
	var passwordHash string
	var mustChange int

	err := database.DB.QueryRow(
		"SELECT id, name, password_hash, must_change_password FROM teachers WHERE email = ?",
		teacher.Email,
	).Scan(&id, &name, &passwordHash, &mustChange)

	if err == sql.ErrNoRows {
		http.Error(w, "Invalid email or password", http.StatusUnauthorized)
		return
	}

	if err != nil {
		http.Error(w, "Database error", http.StatusInternalServerError)
		return
	}

	if bcrypt.CompareHashAndPassword(
		[]byte(passwordHash),
		[]byte(teacher.Password),
	) != nil {
		http.Error(w, "Invalid email or password", http.StatusUnauthorized)
		return
	}

	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		http.Error(w, "Session creation failed", http.StatusInternalServerError)
		return
	}

	token := hex.EncodeToString(tokenBytes)

	sessionMu.Lock()
	sessions[token] = teacherSession{
		TeacherID: id,
		ExpiresAt: time.Now().Add(sessionDuration),
	}
	sessionMu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     "teacher_session",
		Value:    token,
		Path:     "/teacher/",
		MaxAge:   int(sessionDuration.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil,
	})

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message":    "Teacher Login Successful",
		"teacher_id": id,
		"name":       name,
		"redirect": func() string {
			if mustChange != 0 {
				return "/teacher/change-password"
			}
			return "/teacher/dashboard"
		}(),
	})
}

func GetLoggedInTeacherID(r *http.Request) (int, bool) {
	cookie, err := r.Cookie("teacher_session")
	if err != nil {
		return 0, false
	}

	sessionMu.RLock()
	session, exists := sessions[cookie.Value]
	sessionMu.RUnlock()

	if !exists {
		return 0, false
	}

	if time.Now().After(session.ExpiresAt) {
		sessionMu.Lock()
		delete(sessions, cookie.Value)
		sessionMu.Unlock()
		return 0, false
	}

	return session.TeacherID, true
}

func TeacherDashboardHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	teacherID, loggedIn := GetLoggedInTeacherID(r)
	if !loggedIn {
		http.Redirect(w, r, "/teacher/login-page", http.StatusSeeOther)
		return
	}

	var teacher struct {
		Name     string
		Email    string
		Initials string
	}

	err := database.DB.QueryRow(
		"SELECT name, email FROM teachers WHERE id = ?",
		teacherID,
	).Scan(&teacher.Name, &teacher.Email)

	if err != nil {
		http.Error(w, "Teacher information not found", http.StatusInternalServerError)
		return
	}

	var mustChange int
	if err := database.DB.QueryRow("SELECT must_change_password FROM teachers WHERE id = ?", teacherID).Scan(&mustChange); err != nil {
		http.Error(w, "Failed to check password status", http.StatusInternalServerError)
		return
	}
	if mustChange != 0 {
		http.Redirect(w, r, "/teacher/change-password", http.StatusSeeOther)
		return
	}

	// Generate profile initials from the teacher's name.
	parts := strings.Fields(teacher.Name)
	if len(parts) > 0 {
		teacher.Initials = strings.ToUpper(string([]rune(parts[0])[0]))
	}
	if len(parts) > 1 {
		teacher.Initials += strings.ToUpper(string([]rune(parts[len(parts)-1])[0]))
	}

	tmpl, err := template.ParseFiles("teacher/templates/teacher-dashboard.html")
	if err != nil {
		http.Error(w, "Failed to load dashboard", http.StatusInternalServerError)
		return
	}

	if err := tmpl.Execute(w, teacher); err != nil {
		return
	}
}

func TeacherLogoutHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Only POST allowed", http.StatusMethodNotAllowed)
		return
	}

	cookie, err := r.Cookie("teacher_session")
	if err == nil {
		sessionMu.Lock()
		delete(sessions, cookie.Value)
		sessionMu.Unlock()
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "teacher_session",
		Value:    "",
		Path:     "/teacher/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil,
	})

	http.Redirect(w, r, "/teacher/login-page", http.StatusSeeOther)
}

// TeacherChangePasswordHandler lets only the authenticated teacher change their own password.
func TeacherChangePasswordHandler(w http.ResponseWriter, r *http.Request) {
	teacherID, ok := GetLoggedInTeacherID(r)
	if !ok {
		http.Redirect(w, r, "/teacher/login-page", http.StatusSeeOther)
		return
	}
	if r.Method == http.MethodGet {
		var required int
		if err := database.DB.QueryRow("SELECT must_change_password FROM teachers WHERE id = ?", teacherID).Scan(&required); err != nil {
			http.Error(w, "Account unavailable", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		tmpl, err := template.ParseFiles("teacher/templates/change-password.html")
		if err != nil {
			http.Error(w, "Page unavailable", 500)
			return
		}
		_ = tmpl.Execute(w, struct {
			Required bool
			Error    string
		}{Required: required != 0})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", 400)
		return
	}
	oldPass := r.PostFormValue("current_password")
	newPass := r.PostFormValue("new_password")
	confirm := r.PostFormValue("confirm_password")
	errorText := ""
	if len(newPass) < 8 || len(newPass) > 72 {
		errorText = "New password must be 8 to 72 characters."
	}
	if newPass != confirm {
		errorText = "New passwords do not match."
	}
	var hash string
	if err := database.DB.QueryRow("SELECT COALESCE(password_hash, '') FROM teachers WHERE id = ?", teacherID).Scan(&hash); err != nil {
		http.Error(w, "Account unavailable", 500)
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(oldPass)) != nil {
		errorText = "Current password is incorrect."
	}
	if oldPass == newPass {
		errorText = "Choose a different password."
	}
	if errorText != "" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		tmpl, err := template.ParseFiles("teacher/templates/change-password.html")
		if err != nil {
			http.Error(w, "Page unavailable", 500)
			return
		}
		_ = tmpl.Execute(w, struct {
			Required bool
			Error    string
		}{Error: errorText})
		return
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte(newPass), bcrypt.DefaultCost)
	if err != nil {
		http.Error(w, "Unable to update password", 500)
		return
	}
	result, err := database.DB.Exec("UPDATE teachers SET password_hash = ?, must_change_password = 0 WHERE id = ? AND password_hash = ?", string(newHash), teacherID, hash)
	if err != nil {
		http.Error(w, "Unable to update password", 500)
		return
	}
	affected, _ := result.RowsAffected()
	if affected != 1 {
		http.Error(w, "Password was changed elsewhere; please retry", 409)
		return
	}
	http.Redirect(w, r, "/teacher/dashboard", http.StatusSeeOther)
}
