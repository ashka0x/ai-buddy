package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
)

const testPassword = " demo password "

// Хеш получен независимо через Python hashlib.pbkdf2_hmac:
// SHA-256, 600000 итераций, salt=bytes(range(16)), dklen=32.
func fixtureAccount(id, login string) Account {
	a := Account{User: User{ID: id, Role: "intern"}, Login: login}
	for i := range a.PasswordSalt {
		a.PasswordSalt[i] = byte(i)
	}
	hash, _ := hex.DecodeString("fa1e392dca47439a2a608c653141949d77a28a5d2c1eb5ba3a9b55b264aaec0e")
	copy(a.PasswordHash[:], hash)
	return a
}

// Fake не реализует TTL Redis: истечение обязан проверить сам Service.
type testRepository struct {
	mu                                                  sync.Mutex
	accounts                                            map[string]Account
	users                                               map[string]User
	sessions                                            map[[32]byte]Session
	accountErr, userErr, saveErr, sessionErr, deleteErr error
}

func newTestService(t *testing.T) (*Service, *testRepository) {
	t.Helper()
	r := &testRepository{
		accounts: make(map[string]Account), users: make(map[string]User), sessions: make(map[[32]byte]Session),
	}
	for _, a := range []Account{fixtureAccount("u-1", "intern1"), fixtureAccount("u-2", "intern2")} {
		r.accounts[a.Login] = a
		r.users[a.User.ID] = a.User
	}
	s, err := NewService(r, r, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return time.Date(2030, 1, 2, 3, 4, 5, 123456789, time.UTC) }
	return s, r
}

func (r *testRepository) FindAccount(_ context.Context, login string) (Account, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.accountErr != nil {
		return Account{}, r.accountErr
	}
	a, ok := r.accounts[login]
	if !ok {
		return Account{}, apperr.ErrNotFound
	}
	return a, nil
}
func (r *testRepository) FindUser(_ context.Context, id string) (User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.userErr != nil {
		return User{}, r.userErr
	}
	u, ok := r.users[id]
	if !ok {
		return User{}, apperr.ErrNotFound
	}
	return u, nil
}
func (r *testRepository) SaveSession(_ context.Context, s Session) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.saveErr != nil {
		return r.saveErr
	}
	r.sessions[s.TokenHash] = s
	return nil
}
func (r *testRepository) FindSession(_ context.Context, h [32]byte) (Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sessionErr != nil {
		return Session{}, r.sessionErr
	}
	s, ok := r.sessions[h]
	if !ok {
		return Session{}, apperr.ErrNotFound
	}
	return s, nil
}
func (r *testRepository) DeleteSession(_ context.Context, h [32]byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.deleteErr != nil {
		return r.deleteErr
	}
	delete(r.sessions, h)
	return nil
}

func loginFixture(t *testing.T, s *Service, login string) LoginResult {
	t.Helper()
	result, err := s.Login(context.Background(), login, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestDerivePasswordVector(t *testing.T) {
	a := fixtureAccount("u-1", "intern1")
	got, err := derivePassword(testPassword, a.PasswordSalt[:])
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(got) != hex.EncodeToString(a.PasswordHash[:]) {
		t.Fatal("PBKDF2 does not match independent test vector")
	}
}

func TestHashPassword(t *testing.T) {
	salt1, hash1, err := HashPassword(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	salt2, hash2, err := HashPassword(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if salt1 == salt2 || hash1 == hash2 {
		t.Fatal("same password must receive fresh salts and different hashes")
	}
	derived, err := derivePassword(testPassword, salt1[:])
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(derived) != hex.EncodeToString(hash1[:]) {
		t.Fatal("stored salt cannot verify password")
	}
	for _, password := range []string{"", strings.Repeat("a", 1025)} {
		salt, hash, err := HashPassword(password)
		if !errors.Is(err, apperr.ErrInvalidArgument) || salt != ([16]byte{}) || hash != ([32]byte{}) {
			t.Fatal("invalid password must return empty credentials and validation error")
		}
	}
}

func TestNewServiceTTL(t *testing.T) {
	for _, ttl := range []time.Duration{-time.Hour, 0, time.Nanosecond, 999 * time.Microsecond} {
		s, err := NewService(nil, nil, ttl)
		if s != nil || !errors.Is(err, apperr.ErrInvalidArgument) {
			t.Fatalf("invalid TTL %s accepted", ttl)
		}
	}
	if _, err := NewService(nil, nil, time.Millisecond); err != nil {
		t.Fatal(err)
	}
}

func TestLoginStoresHashAndUniqueTokens(t *testing.T) {
	s, r := newTestService(t)
	first := loginFixture(t, s, " intern1 ")
	second := loginFixture(t, s, "intern1")
	if first.AccessToken == second.AccessToken {
		t.Fatal("new login must issue a fresh token")
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(first.AccessToken)
	if err != nil || len(decoded) != 32 {
		t.Fatal("invalid issued token format")
	}
	hash := sha256.Sum256([]byte(first.AccessToken))
	saved, ok := r.sessions[hash]
	if !ok || len(r.sessions) != 2 || saved.TokenHash != hash || saved.UserID != "u-1" {
		t.Fatal("session must be stored by token hash for authenticated user")
	}
	wantExpiry := s.now().Add(time.Hour).UTC().Truncate(time.Millisecond)
	if first.ExpiresAt != wantExpiry || saved.ExpiresAt != wantExpiry || first.User.ID != "u-1" {
		t.Fatal("incorrect login identity or expiry")
	}
}

func TestLoginFailures(t *testing.T) {
	unavailable := fmt.Errorf("redis test failure: %w", apperr.ErrUnavailable)
	for _, tc := range []struct {
		name, login, password string
		setup                 func(*testRepository)
		canceled              bool
		want                  error
	}{
		{name: "empty_login", password: testPassword, want: apperr.ErrInvalidArgument},
		{name: "blank_login", login: " \t", password: testPassword, want: apperr.ErrInvalidArgument},
		{name: "long_login", login: strings.Repeat("a", 129), password: testPassword, want: apperr.ErrInvalidArgument},
		{name: "empty_password", login: "intern1", want: apperr.ErrInvalidArgument},
		{name: "long_password", login: "intern1", password: strings.Repeat("a", 1025), want: apperr.ErrInvalidArgument},
		{name: "unknown_login", login: "missing", password: testPassword, want: apperr.ErrUnauthorized},
		{name: "wrong_password", login: "intern1", password: "wrong", want: apperr.ErrUnauthorized},
		{name: "password_must_not_be_trimmed", login: "intern1", password: strings.TrimSpace(testPassword), want: apperr.ErrUnauthorized},
		{name: "account_storage_failure", login: "intern1", password: testPassword, setup: func(r *testRepository) { r.accountErr = unavailable }, want: apperr.ErrUnavailable},
		{name: "session_storage_failure", login: "intern1", password: testPassword, setup: func(r *testRepository) { r.saveErr = unavailable }, want: apperr.ErrUnavailable},
		{name: "canceled", login: "intern1", password: testPassword, canceled: true, want: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, r := newTestService(t)
			if tc.setup != nil {
				tc.setup(r)
			}
			ctx := context.Background()
			if tc.canceled {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			result, err := s.Login(ctx, tc.login, tc.password)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if result != (LoginResult{}) || len(r.sessions) != 0 {
				t.Fatal("failed login must not issue credentials or persist session")
			}
		})
	}
}

func TestSessionLifecycleAndCurrentRights(t *testing.T) {
	s, r := newTestService(t)
	login := loginFixture(t, s, "intern1")
	u := r.users["u-1"]
	u.Role = "mentor"
	team := "team-updated"
	u.TeamID = &team
	r.users[u.ID] = u
	got, err := s.Authenticate(context.Background(), login.AccessToken)
	if err != nil || got != u {
		t.Fatal("authentication must load current rights from user repository")
	}
	originalNow := s.now()
	s.now = func() time.Time { return login.ExpiresAt }
	if _, err := s.Authenticate(context.Background(), login.AccessToken); !errors.Is(err, apperr.ErrUnauthorized) {
		t.Fatal("session must expire exactly at ExpiresAt")
	}
	s.now = func() time.Time { return originalNow }
	if err := s.Logout(context.Background(), login.AccessToken); err != nil {
		t.Fatal(err)
	}
	if err := s.Logout(context.Background(), login.AccessToken); err != nil {
		t.Fatal("logout must be idempotent")
	}
	if _, err := s.Authenticate(context.Background(), login.AccessToken); !errors.Is(err, apperr.ErrUnauthorized) {
		t.Fatal("logged-out session accepted")
	}
}

func TestAuthenticateFailures(t *testing.T) {
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	hash := sha256.Sum256([]byte(token))
	unavailable := fmt.Errorf("storage test failure: %w", apperr.ErrUnavailable)
	for _, tc := range []struct {
		name  string
		setup func(*Service, *testRepository)
		want  error
	}{
		{"missing_session", nil, apperr.ErrUnauthorized},
		{"redis_unavailable", func(s *Service, r *testRepository) { r.sessionErr = unavailable }, apperr.ErrUnavailable},
		{"expired", func(s *Service, r *testRepository) {
			r.sessions[hash] = Session{UserID: "u-1", ExpiresAt: s.now().Add(-time.Second)}
		}, apperr.ErrUnauthorized},
		{"deleted_user", func(s *Service, r *testRepository) {
			r.sessions[hash] = Session{UserID: "deleted", ExpiresAt: s.now().Add(time.Hour)}
		}, apperr.ErrUnauthorized},
		{"postgres_unavailable", func(s *Service, r *testRepository) {
			r.sessions[hash] = Session{UserID: "u-1", ExpiresAt: s.now().Add(time.Hour)}
			r.userErr = unavailable
		}, apperr.ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, r := newTestService(t)
			if tc.setup != nil {
				tc.setup(s, r)
			}
			user, err := s.Authenticate(context.Background(), token)
			if !errors.Is(err, tc.want) || user != (User{}) {
				t.Fatalf("got user=%+v err=%v, want %v", user, err, tc.want)
			}
		})
	}
}

func TestInvalidTokens(t *testing.T) {
	for _, token := range []string{"", "short", strings.Repeat("!", 43), strings.Repeat("A", 42) + "B", strings.Repeat("A", 44)} {
		s, r := newTestService(t)
		sentinel := errors.New("storage must not be used")
		r.sessionErr = sentinel
		r.deleteErr = sentinel
		hash, err := sessionTokenHash(token)
		if !errors.Is(err, apperr.ErrUnauthorized) || hash != ([32]byte{}) {
			t.Fatal("invalid token accepted")
		}
		if _, err := s.Authenticate(context.Background(), token); !errors.Is(err, apperr.ErrUnauthorized) {
			t.Fatal(err)
		}
		if err := s.Logout(context.Background(), token); !errors.Is(err, apperr.ErrUnauthorized) {
			t.Fatal(err)
		}
	}
}

func TestLogoutStorageFailure(t *testing.T) {
	s, r := newTestService(t)
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	r.deleteErr = fmt.Errorf("redis test failure: %w", apperr.ErrUnavailable)
	if err := s.Logout(context.Background(), token); !errors.Is(err, apperr.ErrUnavailable) {
		t.Fatal("logout must preserve storage failure")
	}
}

func TestParallelUsersStayIsolated(t *testing.T) {
	s, _ := newTestService(t)
	first := loginFixture(t, s, "intern1")
	second := loginFixture(t, s, "intern2")
	var wg sync.WaitGroup
	for _, login := range []LoginResult{first, second} {
		wg.Add(1)
		go func(login LoginResult) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				user, err := s.Authenticate(context.Background(), login.AccessToken)
				if err != nil || user.ID != login.User.ID {
					t.Errorf("cross-user identity or failure: got %s, want %s, err=%v", user.ID, login.User.ID, err)
					return
				}
			}
		}(login)
	}
	wg.Wait()
	if err := s.Logout(context.Background(), first.AccessToken); err != nil {
		t.Fatal(err)
	}
	user, err := s.Authenticate(context.Background(), second.AccessToken)
	if err != nil || user.ID != "u-2" {
		t.Fatal("logout affected another user's session")
	}
}
