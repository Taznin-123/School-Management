package database

import (
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"
)

var DB *sql.DB

func Connect() error {
	var err error

	DB, err = sql.Open("sqlite", "school.db")
	if err != nil {
		return err
	}

	if err = DB.Ping(); err != nil {
		DB.Close()
		return err
	}

	fmt.Println("Database Connected Successfully!")
	return nil
}