package corporate

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// LeaveMock имитирует корпоративный сервис и сохраняет заявки в БД.
// Это тестовые данные, не интеграция с Авито. Ключ идемпотентности — ID действия.
type LeaveMock struct {
	pool    *pgxpool.Pool
	timeout time.Duration
}

func NewLeaveMock(pool *pgxpool.Pool, timeout time.Duration) *LeaveMock {
	return &LeaveMock{pool: pool, timeout: timeout}
}

func (m *LeaveMock) Submit(ctx context.Context, actionID, ownerID, date string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, m.timeout)
	defer cancel()
	var storedDate string
	err := m.pool.QueryRow(ctx, `
		INSERT INTO ai_buddy.mock_leave_requests (action_id, owner_id, leave_date)
		VALUES ($1, $2, $3::date)
		ON CONFLICT (action_id) DO UPDATE SET action_id=EXCLUDED.action_id
		WHERE mock_leave_requests.owner_id=EXCLUDED.owner_id AND mock_leave_requests.leave_date=EXCLUDED.leave_date
		RETURNING to_char(leave_date, 'YYYY-MM-DD')`, actionID, ownerID, date).Scan(&storedDate)
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		ID         string `json:"leave_request_id"`
		Date       string `json:"date"`
		Status     string `json:"status"`
		IsTestData bool   `json:"is_test_data"`
	}{"leave-demo-" + actionID, storedDate, "submitted", true})
}
