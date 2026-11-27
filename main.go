package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
	"school_management/teacher/Database"
	"school_management/teacher/handlers"
)

var db *sql.DB
var adminSessions = struct {
	sync.RWMutex
	tokens map[string]time.Time
}{tokens: make(map[string]time.Time)}

func adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("admin_session")
		if err != nil {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		adminSessions.RLock()
		expires, ok := adminSessions.tokens[cookie.Value]
		adminSessions.RUnlock()
		if !ok || time.Now().After(expires) {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		next(w, r)
	}
}

func adminLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	if cookie, err := r.Cookie("admin_session"); err == nil {
		adminSessions.Lock()
		delete(adminSessions.tokens, cookie.Value)
		adminSessions.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: "admin_session", Value: "", Path: "/admin/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// ================= DATABASE =================

func initDB() {
	var err error

	db, err = sql.Open("sqlite", "school.db")
	if err != nil {
		log.Fatal("Database open error:", err)
	}

	if err = db.Ping(); err != nil {
		log.Fatal("Database connection error:", err)
	}

	studentQuery := `
	CREATE TABLE IF NOT EXISTS students (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		student_id TEXT NOT NULL,
		name TEXT NOT NULL,
		email TEXT,
		phone TEXT,
		class TEXT,
		section TEXT
	);`

	if _, err = db.Exec(studentQuery); err != nil {
		log.Fatal("Student table error:", err)
	}

	teacherQuery := `
	CREATE TABLE IF NOT EXISTS teachers (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		teacher_id TEXT NOT NULL UNIQUE,
		name TEXT NOT NULL,
		email TEXT,
		phone TEXT,
		subject TEXT
	);`

	if _, err = db.Exec(teacherQuery); err != nil {
		log.Fatal("Teacher table error:", err)
	}
	classQuery := `
CREATE TABLE IF NOT EXISTS classes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    class_name TEXT NOT NULL,
    section TEXT NOT NULL,
    room_number TEXT NOT NULL
);`

	if _, err = db.Exec(classQuery); err != nil {
		log.Fatal("Class table error:", err)
	}
	// Subjects table
	subjectQuery := `
CREATE TABLE IF NOT EXISTS subjects (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    subject_code TEXT NOT NULL,
    subject_name TEXT NOT NULL,
    class_name TEXT NOT NULL,
    teacher_name TEXT NOT NULL
);`

	if _, err = db.Exec(subjectQuery); err != nil {
		log.Fatal("Subjects table error:", err)
	}

	routineQuery := `
CREATE TABLE IF NOT EXISTS routines (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    class_name TEXT NOT NULL,
    day TEXT NOT NULL,
    subject_name TEXT NOT NULL,
    teacher_name TEXT NOT NULL,
    start_time TEXT NOT NULL,
    end_time TEXT NOT NULL
);`

	if _, err = db.Exec(routineQuery); err != nil {
		log.Fatal("Routine table error:", err)
	}

	noticeQuery := `
CREATE TABLE IF NOT EXISTS notices (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    title TEXT NOT NULL,
    message TEXT NOT NULL,
    notice_date TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'Published'
);`

	if _, err = db.Exec(noticeQuery); err != nil {
		log.Fatal("Notice table error:", err)
	}

	// Check whether teachers table has password_hash
	var passwordColumnCount int

	err = db.QueryRow(`
    SELECT COUNT(*)
    FROM pragma_table_info('teachers')
    WHERE name = 'password_hash'
`).Scan(&passwordColumnCount)

	if err != nil {
		log.Fatal("Teacher column check error: ", err)
	}

	if passwordColumnCount == 0 {
		_, err = db.Exec(`
        ALTER TABLE teachers
        ADD COLUMN password_hash TEXT
    `)

		if err != nil {
			log.Fatal("Teacher password column error: ", err)
		}
	}

	// Existing teachers remain able to log in; only newly created accounts require a first-login change.
	if _, err = db.Exec(`ALTER TABLE teachers ADD COLUMN must_change_password INTEGER NOT NULL DEFAULT 0`); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		log.Fatal("Teacher password flag migration error: ", err)
	}

	fmt.Println("Database connected!")
	fmt.Println("Students and Teachers tables ready.")
}

// ================= LOGIN PAGE =================

func loginPage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}

	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed",
			http.StatusMethodNotAllowed)
		return
	}

	http.ServeFile(w, r, "templates/login.html")
}

// ================= LOGIN HANDLER =================

func loginHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed",
			http.StatusMethodNotAllowed)
		return
	}

	username := r.FormValue("username")
	password := r.FormValue("password")

	if username == "admin" && password == "123456" {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			http.Error(w, "Session unavailable", 500)
			return
		}
		token := hex.EncodeToString(raw)
		adminSessions.Lock()
		adminSessions.tokens[token] = time.Now().Add(8 * time.Hour)
		adminSessions.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "admin_session", Value: token, Path: "/admin/", MaxAge: 28800, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil})
		http.Redirect(w, r, "/admin/dashboard",
			http.StatusSeeOther)
		return
	}

	http.Error(w, "Invalid username or password",
		http.StatusUnauthorized)
}

// ================= DASHBOARD =================

func dashboardHandler(w http.ResponseWriter, r *http.Request) {
	var totalStudents int

	err := db.QueryRow(
		"SELECT COUNT(*) FROM students",
	).Scan(&totalStudents)

	if err != nil {
		log.Println("Count students error:", err)
		http.Error(w, "Failed to count students",
			http.StatusInternalServerError)
		return
	}

	data := struct {
		TotalStudents int
	}{
		TotalStudents: totalStudents,
	}

	tmpl, err := template.ParseFiles("templates/dashboard.html")
	if err != nil {
		log.Println("Dashboard template error:", err)
		http.Error(w, "Failed to load dashboard",
			http.StatusInternalServerError)
		return
	}

	if err := tmpl.Execute(w, data); err != nil {
		log.Println("Dashboard display error:", err)
	}
}

// ================= STUDENT MODEL =================

type Student struct {
	ID      string
	Name    string
	Class   string
	Section string
	Email   string
	Phone   string
}

// ================= STUDENT LIST =================

func studentsHandler(w http.ResponseWriter, r *http.Request) {
	rows, err := db.Query(`
		SELECT student_id, name, class, section, email, phone
		FROM students
		ORDER BY id DESC
	`)
	if err != nil {
		log.Println("Students query error:", err)
		http.Error(w, "Failed to load students",
			http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	var students []Student

	for rows.Next() {
		var s Student

		if err := rows.Scan(
			&s.ID,
			&s.Name,
			&s.Class,
			&s.Section,
			&s.Email,
			&s.Phone,
		); err != nil {
			log.Println("Student scan error:", err)
			http.Error(w, "Failed to read student data",
				http.StatusInternalServerError)
			return
		}

		students = append(students, s)
	}

	if err := rows.Err(); err != nil {
		log.Println("Student rows error:", err)
		http.Error(w, "Failed to read students",
			http.StatusInternalServerError)
		return
	}

	tmpl, err := template.ParseFiles("templates/students.html")
	if err != nil {
		log.Println("Students template error:", err)
		http.Error(w, "Failed to load students page",
			http.StatusInternalServerError)
		return
	}

	if err := tmpl.Execute(w, students); err != nil {
		log.Println("Students display error:", err)
	}
}

// ================= ADD STUDENT =================

func addStudentHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed",
			http.StatusMethodNotAllowed)
		return
	}

	studentID := strings.TrimSpace(r.FormValue("student_id"))
	name := strings.TrimSpace(r.FormValue("name"))
	email := strings.TrimSpace(r.FormValue("email"))
	phone := strings.TrimSpace(r.FormValue("phone"))
	class := strings.TrimSpace(r.FormValue("class"))
	section := strings.TrimSpace(r.FormValue("section"))

	if studentID == "" || name == "" {
		http.Error(w, "Student ID and name are required",
			http.StatusBadRequest)
		return
	}

	_, err := db.Exec(`
		INSERT INTO students
		(student_id, name, email, phone, class, section)
		VALUES (?, ?, ?, ?, ?, ?)
	`, studentID, name, email, phone, class, section)

	if err != nil {
		log.Println("Add student error:", err)
		http.Error(w, "Failed to save student",
			http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, "/admin/students",
		http.StatusSeeOther)
}

// ================= EDIT STUDENT PAGE =================

func editStudentPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed",
			http.StatusMethodNotAllowed)
		return
	}

	studentID := strings.TrimSpace(r.URL.Query().Get("id"))

	if studentID == "" {
		http.Error(w, "Student ID is required",
			http.StatusBadRequest)
		return
	}

	var s Student

	err := db.QueryRow(`
		SELECT student_id, name, class, section, email, phone
		FROM students
		WHERE student_id = ?
		LIMIT 1
	`, studentID).Scan(
		&s.ID,
		&s.Name,
		&s.Class,
		&s.Section,
		&s.Email,
		&s.Phone,
	)

	if err != nil {
		log.Println("Edit student error:", err)
		http.Error(w, "Student not found",
			http.StatusNotFound)
		return
	}

	tmpl, err := template.ParseFiles("templates/edit_student.html")
	if err != nil {
		log.Println("Edit student template error:", err)
		http.Error(w, "Failed to load edit page",
			http.StatusInternalServerError)
		return
	}

	if err := tmpl.Execute(w, s); err != nil {
		log.Println("Student edit display error:", err)
	}
}

// ================= UPDATE STUDENT =================

func editStudentHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed",
			http.StatusMethodNotAllowed)
		return
	}

	studentID := strings.TrimSpace(r.FormValue("student_id"))
	name := strings.TrimSpace(r.FormValue("name"))
	email := strings.TrimSpace(r.FormValue("email"))
	phone := strings.TrimSpace(r.FormValue("phone"))
	class := strings.TrimSpace(r.FormValue("class"))
	section := strings.TrimSpace(r.FormValue("section"))

	if studentID == "" || name == "" {
		http.Error(w, "Student ID and name are required",
			http.StatusBadRequest)
		return
	}

	result, err := db.Exec(`
		UPDATE students
		SET name = ?, email = ?, phone = ?, class = ?, section = ?
		WHERE student_id = ?
	`, name, email, phone, class, section, studentID)

	if err != nil {
		log.Println("Update student error:", err)
		http.Error(w, "Failed to update student",
			http.StatusInternalServerError)
		return
	}

	affected, err := result.RowsAffected()
	if err != nil {
		log.Println("Student rows affected error:", err)
		http.Error(w, "Failed to verify update",
			http.StatusInternalServerError)
		return
	}

	if affected == 0 {
		http.Error(w, "Student not found",
			http.StatusNotFound)
		return
	}

	http.Redirect(w, r, "/admin/students",
		http.StatusSeeOther)
}

// ================= DELETE STUDENT =================

func deleteStudentHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed",
			http.StatusMethodNotAllowed)
		return
	}

	studentID := strings.TrimSpace(r.FormValue("student_id"))

	if studentID == "" {
		http.Error(w, "Student ID is required",
			http.StatusBadRequest)
		return
	}

	_, err := db.Exec(
		"DELETE FROM students WHERE student_id = ?",
		studentID,
	)
	if err != nil {
		log.Println("Delete student error:", err)
		http.Error(w, "Failed to delete student",
			http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, "/admin/students",
		http.StatusSeeOther)
}

// ================= TEACHER MODEL =================

type Teacher struct {
	ID        int
	TeacherID string
	Name      string
	Email     string
	Phone     string
	Subject   string
}

// ================= TEACHER LIST =================

func teachersHandler(w http.ResponseWriter, r *http.Request) {
	rows, err := db.Query(`
		SELECT id, teacher_id, name, email, phone, subject
		FROM teachers
		ORDER BY id DESC
	`)
	if err != nil {
		log.Println("Teachers query error:", err)
		http.Error(w, "Failed to load teachers",
			http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	var teachers []Teacher

	for rows.Next() {
		var t Teacher

		if err := rows.Scan(
			&t.ID,
			&t.TeacherID,
			&t.Name,
			&t.Email,
			&t.Phone,
			&t.Subject,
		); err != nil {
			log.Println("Teacher scan error:", err)
			http.Error(w, "Failed to read teacher data",
				http.StatusInternalServerError)
			return
		}

		teachers = append(teachers, t)
	}

	if err := rows.Err(); err != nil {
		log.Println("Teacher rows error:", err)
		http.Error(w, "Failed to read teachers",
			http.StatusInternalServerError)
		return
	}

	tmpl, err := template.ParseFiles("templates/teachers.html")
	if err != nil {
		log.Println("Teachers template error:", err)
		http.Error(w, "Failed to load teachers page",
			http.StatusInternalServerError)
		return
	}

	if err := tmpl.Execute(w, teachers); err != nil {
		log.Println("Teachers display error:", err)
	}
}

// ================= ADD TEACHER =================

func addTeacherHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed",
			http.StatusMethodNotAllowed)
		return
	}

	teacherID := strings.TrimSpace(r.FormValue("teacher_id"))
	name := strings.TrimSpace(r.FormValue("name"))
	email := strings.TrimSpace(r.FormValue("email"))
	phone := strings.TrimSpace(r.FormValue("phone"))
	subject := strings.TrimSpace(r.FormValue("subject"))
	password := r.FormValue("password")

	if email == "" || password == "" {
		http.Error(w, "Email and password are required", http.StatusBadRequest)
		return
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		http.Error(w, "Failed to secure password", http.StatusInternalServerError)
		return
	}

	if teacherID == "" || name == "" {
		http.Error(w, "Teacher ID and name are required",
			http.StatusBadRequest)
		return
	}

	_, err = db.Exec(`
    INSERT INTO teachers
    (teacher_id, name, email, phone, subject, password_hash, must_change_password)
    VALUES (?, ?, ?, ?, ?, ?, 1)
`, teacherID, name, email, phone, subject, string(hashedPassword))
	if err != nil {
		log.Println("Add teacher error:", err)
		http.Error(w,
			"Failed to save teacher. Teacher ID may already exist.",
			http.StatusBadRequest)
		return
	}

	http.Redirect(w, r, "/admin/teachers",
		http.StatusSeeOther)
}

// ================= EDIT TEACHER PAGE =================

func editTeacherPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed",
			http.StatusMethodNotAllowed)
		return
	}

	id := strings.TrimSpace(r.URL.Query().Get("id"))

	if id == "" {
		http.Error(w, "Teacher ID is required",
			http.StatusBadRequest)
		return
	}

	var t Teacher

	err := db.QueryRow(`
		SELECT id, teacher_id, name, email, phone, subject
		FROM teachers
		WHERE id = ?
	`, id).Scan(
		&t.ID,
		&t.TeacherID,
		&t.Name,
		&t.Email,
		&t.Phone,
		&t.Subject,
	)

	if err != nil {
		log.Println("Edit teacher error:", err)
		http.Error(w, "Teacher not found",
			http.StatusNotFound)
		return
	}

	tmpl, err := template.ParseFiles("templates/edit_teacher.html")
	if err != nil {
		log.Println("Edit teacher template error:", err)
		http.Error(w, "Failed to load edit page",
			http.StatusInternalServerError)
		return
	}

	if err := tmpl.Execute(w, t); err != nil {
		log.Println("Teacher edit display error:", err)
	}
}

func changeTeacherPasswordPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		http.Error(w, "Teacher ID is required", http.StatusBadRequest)
		return
	}

	var t Teacher

	err := db.QueryRow(`
		SELECT id, name, email
		FROM teachers
		WHERE id = ?
	`, id).Scan(&t.ID, &t.Name, &t.Email)

	if err != nil {
		http.Error(w, "Teacher not found", http.StatusNotFound)
		return
	}

	tmpl, err := template.ParseFiles("templates/change_teacher_password.html")
	if err != nil {
		log.Println("Password page error:", err)
		http.Error(w, "Failed to load page", http.StatusInternalServerError)
		return
	}

	if err := tmpl.Execute(w, t); err != nil {
		log.Println("Password page display error:", err)
	}
}

func changeTeacherPasswordHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	id := strings.TrimSpace(r.FormValue("id"))
	password := r.FormValue("password")

	if id == "" || len(password) < 8 {
		http.Error(w, "Teacher ID and password of at least 8 characters are required", http.StatusBadRequest)
		return
	}

	hashedPassword, err := bcrypt.GenerateFromPassword(
		[]byte(password),
		bcrypt.DefaultCost,
	)
	if err != nil {
		log.Println("Password hashing error:", err)
		http.Error(w, "Failed to secure password", http.StatusInternalServerError)
		return
	}

	result, err := db.Exec(`
		UPDATE teachers
		SET password_hash = ?
		WHERE id = ?
	`, string(hashedPassword), id)

	if err != nil {
		log.Println("Change teacher password error:", err)
		http.Error(w, "Failed to update password", http.StatusInternalServerError)
		return
	}

	affected, err := result.RowsAffected()
	if err != nil || affected == 0 {
		http.Error(w, "Teacher not found", http.StatusNotFound)
		return
	}

	http.Redirect(w, r, "/admin/teachers", http.StatusSeeOther)
}

// ================= UPDATE TEACHER =================

func editTeacherHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed",
			http.StatusMethodNotAllowed)
		return
	}

	id := strings.TrimSpace(r.FormValue("id"))
	name := strings.TrimSpace(r.FormValue("name"))
	email := strings.TrimSpace(r.FormValue("email"))
	phone := strings.TrimSpace(r.FormValue("phone"))
	subject := strings.TrimSpace(r.FormValue("subject"))

	if id == "" || name == "" {
		http.Error(w, "ID and name are required",
			http.StatusBadRequest)
		return
	}

	result, err := db.Exec(`
		UPDATE teachers
		SET name = ?, email = ?, phone = ?, subject = ?
		WHERE id = ?
	`, name, email, phone, subject, id)

	if err != nil {
		log.Println("Update teacher error:", err)
		http.Error(w, "Failed to update teacher",
			http.StatusInternalServerError)
		return
	}

	affected, err := result.RowsAffected()
	if err != nil {
		log.Println("Teacher rows affected error:", err)
		http.Error(w, "Failed to verify update",
			http.StatusInternalServerError)
		return
	}

	if affected == 0 {
		http.Error(w, "Teacher not found",
			http.StatusNotFound)
		return
	}

	http.Redirect(w, r, "/admin/teachers",
		http.StatusSeeOther)
}

// ================= DELETE TEACHER =================

func deleteTeacherHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed",
			http.StatusMethodNotAllowed)
		return
	}

	id := strings.TrimSpace(r.FormValue("teacher_id"))

	if id == "" {
		http.Error(w, "Teacher ID is required",
			http.StatusBadRequest)
		return
	}

	_, err := db.Exec(
		"DELETE FROM teachers WHERE id = ?",
		id,
	)
	if err != nil {
		log.Println("Delete teacher error:", err)
		http.Error(w, "Failed to delete teacher",
			http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, "/admin/teachers",
		http.StatusSeeOther)
}

type SchoolClass struct {
	ID         int
	ClassName  string
	Section    string
	RoomNumber string
}

// Show classes
func classesHandler(w http.ResponseWriter, r *http.Request) {
	rows, err := db.Query(`
        SELECT id, class_name, section, room_number
        FROM classes ORDER BY id DESC
    `)
	if err != nil {
		http.Error(w, "Failed to load classes", 500)
		return
	}
	defer rows.Close()

	var classes []SchoolClass

	for rows.Next() {
		var c SchoolClass

		if err := rows.Scan(
			&c.ID, &c.ClassName, &c.Section, &c.RoomNumber,
		); err != nil {
			http.Error(w, "Failed to read classes", 500)
			return
		}

		classes = append(classes, c)
	}

	if err := rows.Err(); err != nil {
		http.Error(w, "Failed to read classes", 500)
		return
	}

	tmpl, err := template.ParseFiles("templates/classes.html")
	if err != nil {
		log.Println(err)
		http.Error(w, "Classes template not found", 500)
		return
	}

	if err := tmpl.Execute(w, classes); err != nil {
		log.Println(err)
	}
}

// Add class
func addClassHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}

	name := strings.TrimSpace(r.FormValue("class_name"))
	section := strings.TrimSpace(r.FormValue("section"))
	room := strings.TrimSpace(r.FormValue("room_number"))

	if name == "" || section == "" || room == "" {
		http.Error(w, "All fields are required", 400)
		return
	}

	_, err := db.Exec(`
        INSERT INTO classes (class_name, section, room_number)
        VALUES (?, ?, ?)
    `, name, section, room)

	if err != nil {
		log.Println(err)
		http.Error(w, "Failed to add class", 500)
		return
	}

	http.Redirect(w, r, "/admin/classes", http.StatusSeeOther)
}

// Edit class page
func editClassPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", 405)
		return
	}

	id := r.URL.Query().Get("id")

	var c SchoolClass

	err := db.QueryRow(`
        SELECT id, class_name, section, room_number
        FROM classes WHERE id = ?
    `, id).Scan(
		&c.ID, &c.ClassName, &c.Section, &c.RoomNumber,
	)

	if err != nil {
		http.Error(w, "Class not found", 404)
		return
	}

	tmpl, err := template.ParseFiles("templates/edit_class.html")
	if err != nil {
		log.Println(err)
		http.Error(w, "Edit template not found", 500)
		return
	}

	if err := tmpl.Execute(w, c); err != nil {
		log.Println(err)
	}
}

// Update class
func editClassHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}

	id := r.FormValue("id")
	name := strings.TrimSpace(r.FormValue("class_name"))
	section := strings.TrimSpace(r.FormValue("section"))
	room := strings.TrimSpace(r.FormValue("room_number"))

	if id == "" || name == "" || section == "" || room == "" {
		http.Error(w, "All fields are required", 400)
		return
	}

	result, err := db.Exec(`
        UPDATE classes
        SET class_name = ?, section = ?, room_number = ?
        WHERE id = ?
    `, name, section, room, id)

	if err != nil {
		log.Println(err)
		http.Error(w, "Failed to update class", 500)
		return
	}

	affected, err := result.RowsAffected()
	if err != nil {
		http.Error(w, "Could not verify update", 500)
		return
	}
	if affected == 0 {
		http.Error(w, "Class not found", 404)
		return
	}

	http.Redirect(w, r, "/admin/classes", http.StatusSeeOther)
}

// Delete class
func deleteClassHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}

	id := r.FormValue("id")
	if id == "" {
		http.Error(w, "Class ID required", 400)
		return
	}

	result, err := db.Exec(
		"DELETE FROM classes WHERE id = ?", id,
	)
	if err != nil {
		log.Println(err)
		http.Error(w, "Failed to delete class", 500)
		return
	}

	affected, err := result.RowsAffected()
	if err != nil {
		http.Error(w, "Could not verify deletion", 500)
		return
	}
	if affected == 0 {
		http.Error(w, "Class not found", 404)
		return
	}

	http.Redirect(w, r, "/admin/classes", http.StatusSeeOther)
}

// ================= SUBJECT MODEL =================

type Subject struct {
	ID          int
	SubjectCode string
	SubjectName string
	ClassName   string
	TeacherName string
}

// ================= SUBJECT LIST =================

func subjectsHandler(w http.ResponseWriter, r *http.Request) {
	rows, err := db.Query(`
        SELECT id, subject_code, subject_name,
               class_name, teacher_name
        FROM subjects
        ORDER BY id DESC
    `)
	if err != nil {
		log.Println("Subjects query error:", err)
		http.Error(w, "Failed to load subjects", 500)
		return
	}
	defer rows.Close()

	var subjects []Subject

	for rows.Next() {
		var s Subject

		err := rows.Scan(
			&s.ID,
			&s.SubjectCode,
			&s.SubjectName,
			&s.ClassName,
			&s.TeacherName,
		)
		if err != nil {
			log.Println(err)
			http.Error(w, "Failed to read subjects", 500)
			return
		}

		subjects = append(subjects, s)
	}

	if err := rows.Err(); err != nil {
		log.Println(err)
		http.Error(w, "Failed to read subjects", 500)
		return
	}

	tmpl, err := template.ParseFiles("templates/subjects.html")
	if err != nil {
		log.Println("Subjects template error:", err)
		http.Error(w, "Subjects page not found", 500)
		return
	}

	if err := tmpl.Execute(w, subjects); err != nil {
		log.Println(err)
	}
}

// ================= ADD SUBJECT =================

func addSubjectHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}

	code := strings.TrimSpace(r.FormValue("subject_code"))
	name := strings.TrimSpace(r.FormValue("subject_name"))
	class := strings.TrimSpace(r.FormValue("class_name"))
	teacher := strings.TrimSpace(r.FormValue("teacher_name"))

	if code == "" || name == "" || class == "" || teacher == "" {
		http.Error(w, "All fields are required", 400)
		return
	}

	_, err := db.Exec(`
        INSERT INTO subjects
        (subject_code, subject_name, class_name, teacher_name)
        VALUES (?, ?, ?, ?)
    `, code, name, class, teacher)

	if err != nil {
		log.Println("Add subject error:", err)
		http.Error(w, "Failed to add subject", 500)
		return
	}

	http.Redirect(w, r, "/admin/subjects", http.StatusSeeOther)
}

// ================= EDIT SUBJECT PAGE =================

func editSubjectPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", 405)
		return
	}

	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		http.Error(w, "Subject ID is required", 400)
		return
	}

	var s Subject

	err := db.QueryRow(`
        SELECT id, subject_code, subject_name,
               class_name, teacher_name
        FROM subjects
        WHERE id = ?
    `, id).Scan(
		&s.ID,
		&s.SubjectCode,
		&s.SubjectName,
		&s.ClassName,
		&s.TeacherName,
	)

	if err != nil {
		log.Println("Find subject error:", err)
		http.Error(w, "Subject not found", 404)
		return
	}

	tmpl, err := template.ParseFiles("templates/edit_subject.html")
	if err != nil {
		log.Println(err)
		http.Error(w, "Edit subject page not found", 500)
		return
	}

	if err := tmpl.Execute(w, s); err != nil {
		log.Println(err)
	}
}

// ================= UPDATE SUBJECT =================

func editSubjectHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}

	id := strings.TrimSpace(r.FormValue("id"))
	code := strings.TrimSpace(r.FormValue("subject_code"))
	name := strings.TrimSpace(r.FormValue("subject_name"))
	class := strings.TrimSpace(r.FormValue("class_name"))
	teacher := strings.TrimSpace(r.FormValue("teacher_name"))

	if id == "" || code == "" || name == "" ||
		class == "" || teacher == "" {
		http.Error(w, "All fields are required", 400)
		return
	}

	result, err := db.Exec(`
        UPDATE subjects
        SET subject_code = ?, subject_name = ?,
            class_name = ?, teacher_name = ?
        WHERE id = ?
    `, code, name, class, teacher, id)

	if err != nil {
		log.Println("Update subject error:", err)
		http.Error(w, "Failed to update subject", 500)
		return
	}

	affected, err := result.RowsAffected()
	if err != nil {
		http.Error(w, "Could not verify update", 500)
		return
	}
	if affected == 0 {
		http.Error(w, "Subject not found", 404)
		return
	}

	http.Redirect(w, r, "/admin/subjects", http.StatusSeeOther)
}

// ================= DELETE SUBJECT =================

func deleteSubjectHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}

	id := strings.TrimSpace(r.FormValue("id"))
	if id == "" {
		http.Error(w, "Subject ID is required", 400)
		return
	}

	result, err := db.Exec(
		"DELETE FROM subjects WHERE id = ?", id,
	)
	if err != nil {
		log.Println("Delete subject error:", err)
		http.Error(w, "Failed to delete subject", 500)
		return
	}

	affected, err := result.RowsAffected()
	if err != nil {
		http.Error(w, "Could not verify deletion", 500)
		return
	}
	if affected == 0 {
		http.Error(w, "Subject not found", 404)
		return
	}

	http.Redirect(w, r, "/admin/subjects", http.StatusSeeOther)
}

// ================= ROUTINE MODEL =================

type Routine struct {
	ID          int
	ClassName   string
	Day         string
	SubjectName string
	TeacherName string
	StartTime   string
	EndTime     string
}

// ================= VIEW ROUTINES =================

func routinesHandler(w http.ResponseWriter, r *http.Request) {
	rows, err := db.Query(`
        SELECT id, class_name, day, subject_name,
               teacher_name, start_time, end_time
        FROM routines
        ORDER BY
            CASE day
                WHEN 'Sunday' THEN 1
                WHEN 'Monday' THEN 2
                WHEN 'Tuesday' THEN 3
                WHEN 'Wednesday' THEN 4
                WHEN 'Thursday' THEN 5
                WHEN 'Friday' THEN 6
                WHEN 'Saturday' THEN 7
                ELSE 8
            END,
            start_time
    `)
	if err != nil {
		log.Println(err)
		http.Error(w, "Failed to load routines", 500)
		return
	}
	defer rows.Close()

	var routines []Routine

	for rows.Next() {
		var item Routine

		err := rows.Scan(
			&item.ID,
			&item.ClassName,
			&item.Day,
			&item.SubjectName,
			&item.TeacherName,
			&item.StartTime,
			&item.EndTime,
		)
		if err != nil {
			log.Println(err)
			http.Error(w, "Failed to read routines", 500)
			return
		}

		routines = append(routines, item)
	}

	if err := rows.Err(); err != nil {
		log.Println(err)
		http.Error(w, "Failed to read routines", 500)
		return
	}

	tmpl, err := template.ParseFiles("templates/routines.html")
	if err != nil {
		log.Println(err)
		http.Error(w, "Routine page not found", 500)
		return
	}

	if err := tmpl.Execute(w, routines); err != nil {
		log.Println(err)
	}
}

// ================= ADD ROUTINE =================

func addRoutineHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}

	className := strings.TrimSpace(r.FormValue("class_name"))
	day := strings.TrimSpace(r.FormValue("day"))
	subject := strings.TrimSpace(r.FormValue("subject_name"))
	teacher := strings.TrimSpace(r.FormValue("teacher_name"))
	start := strings.TrimSpace(r.FormValue("start_time"))
	end := strings.TrimSpace(r.FormValue("end_time"))

	if className == "" || day == "" || subject == "" ||
		teacher == "" || start == "" || end == "" {
		http.Error(w, "All fields are required", 400)
		return
	}

	if end <= start {
		http.Error(w, "End time must be after start time", 400)
		return
	}

	_, err := db.Exec(`
        INSERT INTO routines
        (class_name, day, subject_name, teacher_name,
         start_time, end_time)
        VALUES (?, ?, ?, ?, ?, ?)
    `, className, day, subject, teacher, start, end)

	if err != nil {
		log.Println("Add routine error:", err)
		http.Error(w, "Failed to add routine", 500)
		return
	}

	http.Redirect(w, r, "/admin/routines", http.StatusSeeOther)
}

// ================= EDIT ROUTINE PAGE =================

func editRoutinePage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", 405)
		return
	}

	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		http.Error(w, "Routine ID is required", 400)
		return
	}

	var item Routine

	err := db.QueryRow(`
        SELECT id, class_name, day, subject_name,
               teacher_name, start_time, end_time
        FROM routines
        WHERE id = ?
    `, id).Scan(
		&item.ID,
		&item.ClassName,
		&item.Day,
		&item.SubjectName,
		&item.TeacherName,
		&item.StartTime,
		&item.EndTime,
	)

	if err != nil {
		log.Println(err)
		http.Error(w, "Routine not found", 404)
		return
	}

	tmpl, err := template.ParseFiles("templates/edit_routine.html")
	if err != nil {
		log.Println(err)
		http.Error(w, "Edit page not found", 500)
		return
	}

	if err := tmpl.Execute(w, item); err != nil {
		log.Println(err)
	}
}

// ================= UPDATE ROUTINE =================

func editRoutineHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}

	id := strings.TrimSpace(r.FormValue("id"))
	className := strings.TrimSpace(r.FormValue("class_name"))
	day := strings.TrimSpace(r.FormValue("day"))
	subject := strings.TrimSpace(r.FormValue("subject_name"))
	teacher := strings.TrimSpace(r.FormValue("teacher_name"))
	start := strings.TrimSpace(r.FormValue("start_time"))
	end := strings.TrimSpace(r.FormValue("end_time"))

	if id == "" || className == "" || day == "" ||
		subject == "" || teacher == "" || start == "" || end == "" {
		http.Error(w, "All fields are required", 400)
		return
	}

	if end <= start {
		http.Error(w, "End time must be after start time", 400)
		return
	}

	result, err := db.Exec(`
        UPDATE routines
        SET class_name = ?, day = ?, subject_name = ?,
            teacher_name = ?, start_time = ?, end_time = ?
        WHERE id = ?
    `, className, day, subject, teacher, start, end, id)

	if err != nil {
		log.Println(err)
		http.Error(w, "Failed to update routine", 500)
		return
	}

	affected, err := result.RowsAffected()
	if err != nil {
		http.Error(w, "Could not verify update", 500)
		return
	}

	if affected == 0 {
		http.Error(w, "Routine not found", 404)
		return
	}

	http.Redirect(w, r, "/admin/routines", http.StatusSeeOther)
}

// ================= DELETE ROUTINE =================

func deleteRoutineHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}

	id := strings.TrimSpace(r.FormValue("id"))
	if id == "" {
		http.Error(w, "Routine ID is required", 400)
		return
	}

	result, err := db.Exec(
		"DELETE FROM routines WHERE id = ?", id,
	)
	if err != nil {
		log.Println(err)
		http.Error(w, "Failed to delete routine", 500)
		return
	}

	affected, err := result.RowsAffected()
	if err != nil {
		http.Error(w, "Could not verify deletion", 500)
		return
	}

	if affected == 0 {
		http.Error(w, "Routine not found", 404)
		return
	}

	http.Redirect(w, r, "/admin/routines", http.StatusSeeOther)
}

type Notice struct {
	ID         int
	Title      string
	Message    string
	NoticeDate string
	Status     string
}

func noticesHandler(w http.ResponseWriter, r *http.Request) {
	rows, err := db.Query(`
        SELECT id, title, message, notice_date, status
        FROM notices
        ORDER BY id DESC
    `)
	if err != nil {
		log.Println(err)
		http.Error(w, "Failed to load notices", 500)
		return
	}
	defer rows.Close()

	var notices []Notice

	for rows.Next() {
		var n Notice

		if err := rows.Scan(
			&n.ID, &n.Title, &n.Message,
			&n.NoticeDate, &n.Status,
		); err != nil {
			log.Println(err)
			http.Error(w, "Failed to read notices", 500)
			return
		}

		notices = append(notices, n)
	}

	if err := rows.Err(); err != nil {
		log.Println(err)
		http.Error(w, "Failed to read notices", 500)
		return
	}

	tmpl, err := template.ParseFiles("templates/notices.html")
	if err != nil {
		log.Println(err)
		http.Error(w, "Notice page not found", 500)
		return
	}

	if err := tmpl.Execute(w, notices); err != nil {
		log.Println(err)
	}
}

func addNoticeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}

	title := strings.TrimSpace(r.FormValue("title"))
	message := strings.TrimSpace(r.FormValue("message"))
	date := strings.TrimSpace(r.FormValue("notice_date"))
	status := strings.TrimSpace(r.FormValue("status"))

	if title == "" || message == "" || date == "" {
		http.Error(w, "Title, message and date are required", 400)
		return
	}

	if status == "" {
		status = "Published"
	}

	if status != "Published" && status != "Draft" {
		http.Error(w, "Invalid status", 400)
		return
	}

	_, err := db.Exec(`
        INSERT INTO notices (title, message, notice_date, status)
        VALUES (?, ?, ?, ?)
    `, title, message, date, status)

	if err != nil {
		log.Println(err)
		http.Error(w, "Failed to add notice", 500)
		return
	}

	http.Redirect(w, r, "/admin/notices", http.StatusSeeOther)
}

// ================= EDIT NOTICE PAGE =================

func editNoticePage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", 405)
		return
	}

	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		http.Error(w, "Notice ID is required", 400)
		return
	}

	var n Notice

	err := db.QueryRow(`
		SELECT id, title, message, notice_date, status
		FROM notices
		WHERE id = ?
	`, id).Scan(
		&n.ID,
		&n.Title,
		&n.Message,
		&n.NoticeDate,
		&n.Status,
	)

	if err != nil {
		log.Println("Find notice error:", err)
		http.Error(w, "Notice not found", 404)
		return
	}

	tmpl, err := template.ParseFiles("templates/edit_notice.html")
	if err != nil {
		log.Println("Edit notice template error:", err)
		http.Error(w, "Edit notice page not found", 500)
		return
	}

	if err := tmpl.Execute(w, n); err != nil {
		log.Println(err)
	}
}

// ================= UPDATE NOTICE =================

func editNoticeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}

	id := strings.TrimSpace(r.FormValue("id"))
	title := strings.TrimSpace(r.FormValue("title"))
	message := strings.TrimSpace(r.FormValue("message"))
	date := strings.TrimSpace(r.FormValue("notice_date"))
	status := strings.TrimSpace(r.FormValue("status"))

	if id == "" || title == "" || message == "" || date == "" {
		http.Error(w, "All fields are required", 400)
		return
	}

	if status != "Published" && status != "Draft" {
		http.Error(w, "Invalid status", 400)
		return
	}

	result, err := db.Exec(`
		UPDATE notices
		SET title = ?, message = ?, notice_date = ?, status = ?
		WHERE id = ?
	`, title, message, date, status, id)

	if err != nil {
		log.Println("Update notice error:", err)
		http.Error(w, "Failed to update notice", 500)
		return
	}

	affected, err := result.RowsAffected()
	if err != nil {
		http.Error(w, "Could not verify update", 500)
		return
	}

	if affected == 0 {
		http.Error(w, "Notice not found", 404)
		return
	}

	http.Redirect(w, r, "/admin/notices", http.StatusSeeOther)
}

// ================= DELETE NOTICE =================

func deleteNoticeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}

	id := strings.TrimSpace(r.FormValue("id"))
	if id == "" {
		http.Error(w, "Notice ID is required", 400)
		return
	}

	result, err := db.Exec(
		"DELETE FROM notices WHERE id = ?", id,
	)
	if err != nil {
		log.Println("Delete notice error:", err)
		http.Error(w, "Failed to delete notice", 500)
		return
	}

	affected, err := result.RowsAffected()
	if err != nil {
		http.Error(w, "Could not verify deletion", 500)
		return
	}

	if affected == 0 {
		http.Error(w, "Notice not found", 404)
		return
	}

	http.Redirect(w, r, "/admin/notices", http.StatusSeeOther)
}

// ================= REPORTS MANAGEMENT =================

type Reports struct {
	TotalStudents    int
	TotalTeachers    int
	TotalClasses     int
	TotalSubjects    int
	TotalRoutines    int
	TotalNotices     int
	PublishedNotices int
}

func reportsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var report Reports

	err := db.QueryRow("SELECT COUNT(*) FROM students").Scan(&report.TotalStudents)
	if err != nil {
		log.Println("Students report error:", err)
		http.Error(w, "Unable to load student report", http.StatusInternalServerError)
		return
	}

	err = db.QueryRow("SELECT COUNT(*) FROM teachers").Scan(&report.TotalTeachers)
	if err != nil {
		log.Println("Teachers report error:", err)
		http.Error(w, "Unable to load teacher report", http.StatusInternalServerError)
		return
	}

	err = db.QueryRow("SELECT COUNT(*) FROM classes").Scan(&report.TotalClasses)
	if err != nil {
		log.Println("Classes report error:", err)
		http.Error(w, "Unable to load class report", http.StatusInternalServerError)
		return
	}

	err = db.QueryRow("SELECT COUNT(*) FROM subjects").Scan(&report.TotalSubjects)
	if err != nil {
		log.Println("Subjects report error:", err)
		http.Error(w, "Unable to load subject report", http.StatusInternalServerError)
		return
	}

	err = db.QueryRow("SELECT COUNT(*) FROM routines").Scan(&report.TotalRoutines)
	if err != nil {
		log.Println("Routines report error:", err)
		http.Error(w, "Unable to load routine report", http.StatusInternalServerError)
		return
	}

	err = db.QueryRow("SELECT COUNT(*) FROM notices").Scan(&report.TotalNotices)
	if err != nil {
		log.Println("Notices report error:", err)
		http.Error(w, "Unable to load notice report", http.StatusInternalServerError)
		return
	}

	err = db.QueryRow(
		"SELECT COUNT(*) FROM notices WHERE status = ?",
		"Published",
	).Scan(&report.PublishedNotices)

	if err != nil {
		log.Println("Published notices report error:", err)
		http.Error(w, "Unable to load published notices report", http.StatusInternalServerError)
		return
	}

	tmpl, err := template.ParseFiles("templates/reports.html")
	if err != nil {
		log.Println("Reports template error:", err)
		http.Error(w, "Reports page not found", http.StatusInternalServerError)
		return
	}

	if err := tmpl.Execute(w, report); err != nil {
		log.Println("Reports render error:", err)
	}
}
func teacherLoginPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if _, loggedIn := handlers.GetLoggedInTeacherID(r); loggedIn {
		http.Redirect(w, r, "/teacher/dashboard", http.StatusSeeOther)
		return
	}

	http.ServeFile(w, r, "teacher/templates/teacher-login.html")
}

// ================= MAIN =================

func main() {
	initDB()
	if err := database.Connect(); err != nil {
		log.Fatal("Teacher database connection failed: ", err)
	}
	defer database.DB.Close()
	if err := initTeacherFeatures(); err != nil {
		log.Fatal("Teacher features database: ", err)
	}
	http.HandleFunc("/teacher/features/", teacherFeatureHandler)
	http.HandleFunc("/teacher/login", handlers.TeacherLoginHandler)
	http.HandleFunc("/teacher/dashboard", handlers.TeacherDashboardHandler)
	http.HandleFunc("/teacher/logout", handlers.TeacherLogoutHandler)
	http.HandleFunc("/teacher/change-password", handlers.TeacherChangePasswordHandler)
	http.HandleFunc("/teacher/login-page", teacherLoginPage)
	defer db.Close()

	// Login
	http.HandleFunc("/", loginPage)
	http.HandleFunc("/login", loginHandler)
	http.HandleFunc("/admin/logout", adminOnly(adminLogout))

	// Dashboard
	http.HandleFunc("/admin/dashboard", adminOnly(dashboardHandler))

	// Students
	http.HandleFunc("/admin/students", adminOnly(studentsHandler))
	http.HandleFunc("/admin/students/add", adminOnly(addStudentHandler))
	http.HandleFunc("/admin/students/edit-page", adminOnly(editStudentPage))
	http.HandleFunc("/admin/students/edit", adminOnly(editStudentHandler))
	http.HandleFunc("/admin/students/delete", adminOnly(deleteStudentHandler))

	// Teachers
	http.HandleFunc("/admin/teachers", adminOnly(teachersHandler))
	http.HandleFunc("/admin/teachers/add", adminOnly(addTeacherHandler))
	http.HandleFunc("/admin/teachers/edit-page", adminOnly(editTeacherPage))
	http.HandleFunc("/admin/teachers/edit", adminOnly(editTeacherHandler))
	http.HandleFunc("/admin/teachers/delete", adminOnly(deleteTeacherHandler))

	// Classes
	http.HandleFunc("/admin/classes", adminOnly(classesHandler))
	http.HandleFunc("/admin/classes/add", adminOnly(addClassHandler))
	http.HandleFunc("/admin/classes/edit-page", adminOnly(editClassPage))
	http.HandleFunc("/admin/classes/edit", adminOnly(editClassHandler))
	http.HandleFunc("/admin/classes/delete", adminOnly(deleteClassHandler))
	// Subjects
	http.HandleFunc("/admin/subjects", adminOnly(subjectsHandler))
	http.HandleFunc("/admin/subjects/add", adminOnly(addSubjectHandler))
	http.HandleFunc("/admin/subjects/edit-page", adminOnly(editSubjectPage))
	http.HandleFunc("/admin/subjects/edit", adminOnly(editSubjectHandler))
	http.HandleFunc("/admin/subjects/delete", adminOnly(deleteSubjectHandler))
	// Routine Management
	http.HandleFunc("/admin/routines", adminOnly(routinesHandler))
	http.HandleFunc("/admin/routines/add", adminOnly(addRoutineHandler))
	http.HandleFunc("/admin/routines/edit-page", adminOnly(editRoutinePage))
	http.HandleFunc("/admin/routines/edit", adminOnly(editRoutineHandler))
	http.HandleFunc("/admin/routines/delete", adminOnly(deleteRoutineHandler))
	// Notice Management
	http.HandleFunc("/admin/notices", adminOnly(noticesHandler))
	http.HandleFunc("/admin/notices/add", adminOnly(addNoticeHandler))
	http.HandleFunc("/admin/notices/edit-page", adminOnly(editNoticePage))
	http.HandleFunc("/admin/notices/edit", adminOnly(editNoticeHandler))
	http.HandleFunc("/admin/notices/delete", adminOnly(deleteNoticeHandler))
	http.HandleFunc("/admin/reports", adminOnly(reportsHandler))

	// CSS and static files
	http.Handle(
		"/static/",
		http.StripPrefix(
			"/static/",
			http.FileServer(http.Dir("static")),
		),
	)
	http.Handle(
		"/teacher/static/",
		http.StripPrefix(
			"/teacher/static/",
			http.FileServer(http.Dir("teacher/static")),
		),
	)

	fmt.Println("Server running at http://localhost:8080")

	log.Fatal(http.ListenAndServe(":8080", nil))
}
