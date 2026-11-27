COMBINED SCHOOL MANAGEMENT - INTEGRATION NOTES

Base: Scholl Management combined.zip (your existing combined project).
Original Admin and Teacher ZIPs were used as references; existing UI files retained except links needed for password flow.

RUN (Windows PowerShell):
  cd school_management
  go run main.go
  Open http://localhost:8080
  Teacher login: http://localhost:8080/teacher/login-page

PASSWORD FLOW:
- Admin creates a teacher and sets a temporary password (at least 8 characters).
- A new teacher logs in using the initial password, then must change it before accessing their dashboard.
- Existing teachers are grandfathered in: their first-login flag defaults to 0, and they can change passwords from Teacher Settings.
- Teacher changes their own password using the current password; the hash is updated in school.db.
- The previous Admin Change Password routes were unregistered and its link removed.
- Admin routes now require an Admin login session (in-memory; resets on server restart).

IMPORTANT:
- Back up school.db before first run; a new must_change_password column is added automatically.
- For production: replace the demo Admin username/password in main.go with a securely stored password; add CSRF protection, HTTPS, and persistent session storage. Do not deploy publicly with the demo credentials.
- Go compilation/runtime tests could not be completed in the packaging environment because the required Go 1.27 toolchain could not be downloaded. Run go build ./... on your own system.
