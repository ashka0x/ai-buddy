package auth

import "time"

type User struct {
	ID     string
	Role   string
	TeamID *string
}

type Account struct {
	User         User
	Login        string
	PasswordSalt [16]byte
	PasswordHash [32]byte
}

type Session struct {
	TokenHash [32]byte
	UserID    string
	ExpiresAt time.Time
}
