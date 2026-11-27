package main

import (
	"database/sql"
	"fmt"
	"log"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
)

func main() {

	db, err := sql.Open("sqlite", "school.db")
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	password, err := bcrypt.GenerateFromPassword(
		[]byte("123456"),
		bcrypt.DefaultCost,
	)
	if err != nil {
		log.Fatal(err)
	}

	_, err = db.Exec(
		`INSERT INTO teachers (name, email, password_hash)
		 VALUES (?, ?, ?)
		 ON CONFLICT(email) DO UPDATE SET
		 name = excluded.name,
		 password_hash = excluded.password_hash`,
		"Test Teacher",
		"teacher@school.com",
		string(password),
	)

	if err != nil {
		log.Fatal(err)
	}

	fmt.Println("Test Teacher Created Successfully!")
}