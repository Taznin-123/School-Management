package main

import (
	"database/sql"
	"fmt"
	"html/template"
	"net/http"
	"school_management/teacher/handlers"
	"strconv"
	"strings"
	"time"
)

// Teacher features use the same SQLite connection and existing admin-owned tables.
func initTeacherFeatures() error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS teacher_assignments (id INTEGER PRIMARY KEY AUTOINCREMENT, teacher_id INTEGER NOT NULL, class_name TEXT NOT NULL, title TEXT NOT NULL, details TEXT, due_date TEXT, FOREIGN KEY(teacher_id) REFERENCES teachers(id))`,
		`CREATE TABLE IF NOT EXISTS teacher_attendance (id INTEGER PRIMARY KEY AUTOINCREMENT, teacher_id INTEGER NOT NULL, student_id INTEGER NOT NULL, attendance_date TEXT NOT NULL, status TEXT NOT NULL CHECK(status IN ('Present','Absent','Late')), UNIQUE(teacher_id,student_id,attendance_date))`,
		`CREATE TABLE IF NOT EXISTS teacher_marks (id INTEGER PRIMARY KEY AUTOINCREMENT, teacher_id INTEGER NOT NULL, student_id INTEGER NOT NULL, subject TEXT NOT NULL, exam TEXT NOT NULL, marks REAL NOT NULL CHECK(marks>=0 AND marks<=100), UNIQUE(teacher_id,student_id,subject,exam))`,
		`CREATE TABLE IF NOT EXISTS teacher_materials (id INTEGER PRIMARY KEY AUTOINCREMENT, teacher_id INTEGER NOT NULL, class_name TEXT NOT NULL, title TEXT NOT NULL, url TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS teacher_leave_requests (id INTEGER PRIMARY KEY AUTOINCREMENT, teacher_id INTEGER NOT NULL, start_date TEXT NOT NULL, end_date TEXT NOT NULL, reason TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'Pending')`,
		`CREATE TABLE IF NOT EXISTS teacher_messages (id INTEGER PRIMARY KEY AUTOINCREMENT, teacher_id INTEGER NOT NULL, sender TEXT NOT NULL CHECK(sender IN ('Admin','Teacher')), body TEXT NOT NULL, created_at TEXT NOT NULL)`,
	}
	for _, q := range statements {
		if _, err := db.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

type featureRow []string
type featureView struct {
	Title, Name, Email, Notice string
	Columns                    []string
	Rows                       []featureRow
	Form                       template.HTML
	Feature                    string
}

func teacherFeatureHandler(w http.ResponseWriter, r *http.Request) {
	tid, ok := handlers.GetLoggedInTeacherID(r)
	if !ok {
		http.Redirect(w, r, "/teacher/login-page", http.StatusSeeOther)
		return
	}
	var name, email string
	var must int
	if err := db.QueryRow(`SELECT name,email,must_change_password FROM teachers WHERE id=?`, tid).Scan(&name, &email, &must); err != nil {
		http.Redirect(w, r, "/teacher/login-page", http.StatusSeeOther)
		return
	}
	if must != 0 {
		http.Redirect(w, r, "/teacher/change-password", http.StatusSeeOther)
		return
	}
	feature := strings.TrimPrefix(r.URL.Path, "/teacher/features/")
	allowed := map[string]bool{"classes": true, "students": true, "attendance": true, "marks": true, "routine": true, "notices": true, "assignments": true, "materials": true, "leave": true, "messages": true, "profile": true, "performance": true}
	if !allowed[feature] {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodPost {
		if err := saveTeacherFeature(r, tid, feature); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		http.Redirect(w, r, r.URL.Path+"?saved=1", http.StatusSeeOther)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", 405)
		return
	}
	v := featureView{Name: name, Email: email, Feature: feature}
	if r.URL.Query().Get("saved") == "1" {
		v.Notice = "Saved successfully"
	}
	var query string
	var args []interface{}
	switch feature {
	case "classes":
		v.Title = "My Classes"
		v.Columns = []string{"Class", "Section", "Room", "Subject"}
		query = `SELECT DISTINCT c.class_name,c.section,c.room_number,COALESCE(s.subject_name,'') FROM classes c JOIN subjects s ON s.class_name=c.class_name JOIN teachers t ON t.id=? WHERE LOWER(TRIM(s.teacher_name))=LOWER(TRIM(t.name))`
		args = []interface{}{tid}
	case "students":
		v.Title = "My Students"
		v.Columns = []string{"Student ID", "Name", "Class", "Section", "Email"}
		query = `SELECT DISTINCT st.student_id,st.name,st.class,st.section,COALESCE(st.email,'') FROM students st JOIN subjects s ON s.class_name=st.class JOIN teachers t ON t.id=? WHERE LOWER(TRIM(s.teacher_name))=LOWER(TRIM(t.name))`
		args = []interface{}{tid}
	case "routine":
		v.Title = "My Routine"
		v.Columns = []string{"Day", "Class", "Subject", "Start", "End"}
		query = `SELECT r.day,r.class_name,r.subject_name,r.start_time,r.end_time FROM routines r JOIN teachers t ON t.id=? WHERE LOWER(TRIM(r.teacher_name))=LOWER(TRIM(t.name)) ORDER BY r.day,r.start_time`
		args = []interface{}{tid}
	case "notices":
		v.Title = "Notice Board"
		v.Columns = []string{"Title", "Message", "Date"}
		query = `SELECT title,message,notice_date FROM notices WHERE status='Published' ORDER BY id DESC`
	case "attendance":
		v.Title = "Take Attendance"
		v.Columns = []string{"Date", "Student", "Class", "Status"}
		query = `SELECT a.attendance_date,st.name,st.class,a.status FROM teacher_attendance a JOIN students st ON st.id=a.student_id WHERE a.teacher_id=? ORDER BY a.attendance_date DESC LIMIT 100`
		args = []interface{}{tid}
		v.Form = template.HTML(`<form method="POST"><label>Student</label><select name="student_id" required>` + studentOptions(tid) + `</select><label>Date</label><input type="date" name="date" required value="` + time.Now().Format("2006-01-02") + `"><label>Status</label><select name="status"><option>Present</option><option>Absent</option><option>Late</option></select><button>Save Attendance</button></form>`)
	case "marks":
		v.Title = "Exams & Results"
		v.Columns = []string{"Student", "Subject", "Exam", "Marks / 100"}
		query = `SELECT st.name,m.subject,m.exam,CAST(m.marks AS TEXT) FROM teacher_marks m JOIN students st ON st.id=m.student_id WHERE m.teacher_id=? ORDER BY m.id DESC`
		args = []interface{}{tid}
		v.Form = template.HTML(`<form method="POST"><label>Student</label><select name="student_id" required>` + studentOptions(tid) + `</select><label>Subject</label><select name="subject" required>` + subjectOptions(tid) + `</select><label>Exam</label><input name="exam" maxlength="80" required placeholder="Midterm"><label>Marks (0-100)</label><input type="number" name="marks" min="0" max="100" step="0.01" required><button>Save Marks</button></form>`)
	case "assignments":
		v.Title = "Assignments"
		v.Columns = []string{"Class", "Title", "Details", "Due"}
		query = `SELECT class_name,title,COALESCE(details,''),COALESCE(due_date,'') FROM teacher_assignments WHERE teacher_id=? ORDER BY id DESC`
		args = []interface{}{tid}
		v.Form = template.HTML(`<form method="POST"><label>Class</label><select name="class_name" required>` + classOptions(tid) + `</select><label>Title</label><input name="title" required maxlength="120"><label>Instructions</label><textarea name="details"></textarea><label>Due Date</label><input type="date" name="due_date"><button>Create Assignment</button></form>`)
	case "materials":
		v.Title = "Study Materials"
		v.Columns = []string{"Class", "Title", "Link"}
		query = `SELECT class_name,title,url FROM teacher_materials WHERE teacher_id=? ORDER BY id DESC`
		args = []interface{}{tid}
		v.Form = template.HTML(`<form method="POST"><label>Class</label><select name="class_name" required>` + classOptions(tid) + `</select><label>Title</label><input name="title" required><label>HTTPS Link</label><input name="url" type="url" required placeholder="https://..."><button>Add Material</button></form>`)
	case "leave":
		v.Title = "Leave Requests"
		v.Columns = []string{"From", "To", "Reason", "Status"}
		query = `SELECT start_date,end_date,reason,status FROM teacher_leave_requests WHERE teacher_id=? ORDER BY id DESC`
		args = []interface{}{tid}
		v.Form = template.HTML(`<form method="POST"><label>Start</label><input name="start_date" type="date" required><label>End</label><input name="end_date" type="date" required><label>Reason</label><textarea name="reason" required></textarea><button>Submit Request</button></form>`)
	case "messages":
		v.Title = "Messages"
		v.Columns = []string{"From", "Message", "Time"}
		query = `SELECT sender,body,created_at FROM teacher_messages WHERE teacher_id=? ORDER BY id DESC`
		args = []interface{}{tid}
		v.Form = template.HTML(`<form method="POST"><label>Message to Admin</label><textarea name="body" required maxlength="2000"></textarea><button>Send Message</button></form>`)
	case "profile":
		v.Title = "My Profile"
		v.Columns = []string{"Teacher ID", "Name", "Email", "Phone", "Subject"}
		query = `SELECT teacher_id,name,COALESCE(email,''),COALESCE(phone,''),COALESCE(subject,'') FROM teachers WHERE id=?`
		args = []interface{}{tid}
	case "performance":
		v.Title = "Performance Overview"
		v.Columns = []string{"Metric", "Count"}
		query = `SELECT 'Attendance records',CAST(COUNT(*) AS TEXT) FROM teacher_attendance WHERE teacher_id=? UNION ALL SELECT 'Marks entered',CAST(COUNT(*) AS TEXT) FROM teacher_marks WHERE teacher_id=? UNION ALL SELECT 'Assignments created',CAST(COUNT(*) AS TEXT) FROM teacher_assignments WHERE teacher_id=?`
		args = []interface{}{tid, tid, tid}
	}
	if query != "" {
		rows, err := db.Query(query, args...)
		if err != nil {
			http.Error(w, "Unable to load data: "+err.Error(), 500)
			return
		}
		defer rows.Close()
		cols, _ := rows.Columns()
		for rows.Next() {
			values := make([]sql.NullString, len(cols))
			dest := make([]interface{}, len(cols))
			for i := range values {
				dest[i] = &values[i]
			}
			if err := rows.Scan(dest...); err != nil {
				continue
			}
			rr := make(featureRow, len(cols))
			for i, val := range values {
				rr[i] = val.String
			}
			v.Rows = append(v.Rows, rr)
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := featureTemplate.Execute(w, v); err != nil {
		fmt.Println("feature template:", err)
	}
}

func teacherOwnsStudent(tid, sid int) bool {
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM students st JOIN subjects s ON s.class_name=st.class JOIN teachers t ON t.id=? WHERE st.id=? AND LOWER(TRIM(s.teacher_name))=LOWER(TRIM(t.name))`, tid, sid).Scan(&n)
	return n > 0
}
func teacherOwnsClass(tid int, class string) bool {
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM subjects s JOIN teachers t ON t.id=? WHERE s.class_name=? AND LOWER(TRIM(s.teacher_name))=LOWER(TRIM(t.name))`, tid, class).Scan(&n)
	return n > 0
}
func teacherOwnsSubject(tid int, subject string) bool {
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM subjects s JOIN teachers t ON t.id=? WHERE s.subject_name=? AND LOWER(TRIM(s.teacher_name))=LOWER(TRIM(t.name))`, tid, subject).Scan(&n)
	return n > 0
}
func saveTeacherFeature(r *http.Request, tid int, f string) error {
	if err := r.ParseForm(); err != nil {
		return err
	}
	v := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	var err error
	switch f {
	case "attendance", "marks":
		sid, e := strconv.Atoi(v("student_id"))
		if e != nil || !teacherOwnsStudent(tid, sid) {
			return fmt.Errorf("student is not assigned to you")
		}
		if f == "attendance" {
			if _, e = time.Parse("2006-01-02", v("date")); e != nil {
				return fmt.Errorf("invalid date")
			}
			s := v("status")
			if s != "Present" && s != "Absent" && s != "Late" {
				return fmt.Errorf("invalid status")
			}
			_, err = db.Exec(`INSERT INTO teacher_attendance(teacher_id,student_id,attendance_date,status) VALUES(?,?,?,?) ON CONFLICT(teacher_id,student_id,attendance_date) DO UPDATE SET status=excluded.status`, tid, sid, v("date"), s)
		} else {
			if !teacherOwnsSubject(tid, v("subject")) {
				return fmt.Errorf("subject is not assigned to you")
			}
			marks, e := strconv.ParseFloat(v("marks"), 64)
			if e != nil || marks < 0 || marks > 100 {
				return fmt.Errorf("marks must be between 0 and 100")
			}
			if v("exam") == "" {
				return fmt.Errorf("exam is required")
			}
			_, err = db.Exec(`INSERT INTO teacher_marks(teacher_id,student_id,subject,exam,marks) VALUES(?,?,?,?,?) ON CONFLICT(teacher_id,student_id,subject,exam) DO UPDATE SET marks=excluded.marks`, tid, sid, v("subject"), v("exam"), marks)
		}
	case "assignments", "materials":
		if !teacherOwnsClass(tid, v("class_name")) {
			return fmt.Errorf("class is not assigned to you")
		}
		if v("title") == "" {
			return fmt.Errorf("title required")
		}
		if f == "assignments" {
			_, err = db.Exec(`INSERT INTO teacher_assignments(teacher_id,class_name,title,details,due_date) VALUES(?,?,?,?,?)`, tid, v("class_name"), v("title"), v("details"), v("due_date"))
		} else {
			if !strings.HasPrefix(v("url"), "https://") {
				return fmt.Errorf("use an https:// URL")
			}
			_, err = db.Exec(`INSERT INTO teacher_materials(teacher_id,class_name,title,url) VALUES(?,?,?,?)`, tid, v("class_name"), v("title"), v("url"))
		}
	case "leave":
		a, e1 := time.Parse("2006-01-02", v("start_date"))
		b, e2 := time.Parse("2006-01-02", v("end_date"))
		if e1 != nil || e2 != nil || b.Before(a) || v("reason") == "" {
			return fmt.Errorf("invalid leave dates or reason")
		}
		_, err = db.Exec(`INSERT INTO teacher_leave_requests(teacher_id,start_date,end_date,reason) VALUES(?,?,?,?)`, tid, v("start_date"), v("end_date"), v("reason"))
	case "messages":
		if v("body") == "" || len(v("body")) > 2000 {
			return fmt.Errorf("invalid message")
		}
		_, err = db.Exec(`INSERT INTO teacher_messages(teacher_id,sender,body,created_at) VALUES(?,'Teacher',?,?)`, tid, v("body"), time.Now().Format("2006-01-02 15:04"))
	default:
		return fmt.Errorf("read-only feature")
	}
	return err
}
func selectOptions(query string, args ...interface{}) string {
	rows, err := db.Query(query, args...)
	if err != nil {
		return ""
	}
	defer rows.Close()
	var out strings.Builder
	for rows.Next() {
		var value string
		if rows.Scan(&value) == nil {
			e := template.HTMLEscapeString(value)
			out.WriteString(`<option value="` + e + `">` + e + `</option>`)
		}
	}
	return out.String()
}
func studentOptions(tid int) string {
	rows, err := db.Query(`SELECT DISTINCT st.id,st.name,st.student_id FROM students st JOIN subjects s ON s.class_name=st.class JOIN teachers t ON t.id=? WHERE LOWER(TRIM(s.teacher_name))=LOWER(TRIM(t.name)) ORDER BY st.name`, tid)
	if err != nil {
		return ""
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var id int
		var name, code string
		if rows.Scan(&id, &name, &code) == nil {
			b.WriteString(fmt.Sprintf(`<option value="%d">%s (%s)</option>`, id, template.HTMLEscapeString(name), template.HTMLEscapeString(code)))
		}
	}
	return b.String()
}
func classOptions(tid int) string {
	return selectOptions(`SELECT DISTINCT s.class_name FROM subjects s JOIN teachers t ON t.id=? WHERE LOWER(TRIM(s.teacher_name))=LOWER(TRIM(t.name)) ORDER BY s.class_name`, tid)
}
func subjectOptions(tid int) string {
	return selectOptions(`SELECT DISTINCT s.subject_name FROM subjects s JOIN teachers t ON t.id=? WHERE LOWER(TRIM(s.teacher_name))=LOWER(TRIM(t.name)) ORDER BY s.subject_name`, tid)
}

var featureTemplate = template.Must(template.New("feature").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>{{.Title}} | Teacher</title><link rel="stylesheet" href="/teacher/static/css/teacher-dashboard.css"><style>.feature-panel{padding:28px;max-width:1100px;margin:auto}.feature-panel h1{margin:0 0 16px}.feature-card{background:#fff;border-radius:16px;padding:22px;margin:18px 0;box-shadow:0 5px 24px #162b4610;overflow-x:auto}table{width:100%;border-collapse:collapse;text-align:left}td,th{padding:12px;border-bottom:1px solid #e6ebf2}th{color:#445a75;background:#f5f8fc}form{display:grid;gap:12px;max-width:600px}input,select,textarea{width:100%;padding:11px;border:1px solid #c9d5e4;border-radius:9px}button{background:#3d91d9;color:white;border:0;padding:12px;border-radius:9px;cursor:pointer}.notice{color:#147345}.empty{color:#66768b}</style></head><body><div class="app"><aside class="sidebar"><div class="brand"><div class="brand-icon">🏫</div><div>School<br>Management</div></div><p class="menu-title">TEACHER PANEL</p><nav class="nav"><a href="/teacher/dashboard">⌂ <span>Dashboard</span></a><a href="/teacher/features/classes">▤ <span>My Classes</span></a><a href="/teacher/features/students">♟ <span>Students</span></a><a href="/teacher/features/attendance">☑ <span>Attendance</span></a><a href="/teacher/features/assignments">▣ <span>Assignments</span></a><a href="/teacher/features/marks">▥ <span>Exams & Results</span></a><a href="/teacher/features/materials">▰ <span>Study Materials</span></a><a href="/teacher/features/routine">▦ <span>Routine</span></a><a href="/teacher/features/notices">♧ <span>Notices</span></a><a href="/teacher/features/leave">▤ <span>Leave Requests</span></a><a href="/teacher/features/performance">▥ <span>Performance</span></a><a href="/teacher/features/messages">✉ <span>Messages</span></a><a href="/teacher/features/profile">◉ <span>Profile</span></a></nav><div class="sidebar-bottom"><a href="/teacher/change-password">⚙ <span>Settings / Change Password</span></a><form method="POST" action="/teacher/logout"><button>Logout</button></form></div></aside><main class="main"><header class="topbar"><div class="top-profile"><strong>{{.Name}}</strong><small>Teacher</small></div></header><div class="feature-panel"><h1>{{.Title}}</h1>{{if .Notice}}<p class="notice">{{.Notice}}</p>{{end}}{{if .Form}}<section class="feature-card">{{.Form}}</section>{{end}}<section class="feature-card"><table><thead><tr>{{range .Columns}}<th>{{.}}</th>{{end}}</tr></thead><tbody>{{range .Rows}}<tr>{{range .}}<td>{{.}}</td>{{end}}</tr>{{else}}<tr><td class="empty" colspan="6">No records available. For classes, students and routine, Admin must assign the teacher by matching the teacher name in Subjects / Routines.</td></tr>{{end}}</tbody></table></section></div></main></div></body></html>`))
