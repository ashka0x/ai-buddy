package auth

import "context"

type userKey struct{}

// WithUser передаёт обработчику уже проверенного пользователя текущего запроса.
// Помещение пользователя в context само по себе не проверяет его права.
func WithUser(ctx context.Context, user User) context.Context {
	return context.WithValue(ctx, userKey{}, user)
}

func UserFromContext(ctx context.Context) (User, bool) {
	user, ok := ctx.Value(userKey{}).(User)
	return user, ok
}
