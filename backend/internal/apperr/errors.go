package apperr

import "errors"

var (
	// ErrNotFound — запрашиваемая сущность не найдена.
	ErrNotFound = errors.New("not found")

	// ErrInvalidArgument — переданы некорректные данные.
	ErrInvalidArgument = errors.New("invalid argument")

	// ErrConflict — конфликт при создании/обновлении.
	ErrConflict = errors.New("conflict")

	// ErrUnauthorized — личность пользователя не подтверждена.
	ErrUnauthorized = errors.New("unauthorized")

	// ErrForbidden — пользователь определён, но не имеет нужных прав.
	ErrForbidden = errors.New("forbidden")

	// ErrMethodNotAllowed — метод не поддерживается.
	ErrMethodNotAllowed = errors.New("method not allowed")
)
