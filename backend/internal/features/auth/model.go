// Package auth управляет пользовательскими сессиями и отдельными токенами доступа
// Python-агента к MCP на время одного обращения.
package auth

import "time"

type User struct {
	ID     string
	Role   string
	TeamID *string
}

// Account объединяет пользователя и данные проверки пароля для входа.
// За пределами аутентификации передаётся User без логина, соли и хеша пароля.
type Account struct {
	User         User
	Login        string
	PasswordSalt [16]byte
	PasswordHash [32]byte
}

// Session хранит хеш случайного bearer-токена; исходный токен возвращается клиенту.
type Session struct {
	TokenHash [32]byte
	UserID    string
	ExpiresAt time.Time
}
