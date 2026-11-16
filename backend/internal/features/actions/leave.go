package actions

import (
	"bytes"
	"encoding/json"
	"io"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
)

const CreateLeaveKind = "create_leave"

type LeaveArgs struct {
	Date string `json:"date"`
}

var leaveLocation = time.FixedZone("UTC+03:00", 3*60*60)

// ParseLeaveArgs принимает только дату одного дня.
// Для демонстрационного сценария разрешены сегодня и будущие даты
// по времени UTC+03:00.
func ParseLeaveArgs(raw json.RawMessage, now time.Time) (LeaveArgs, error) {
	if now.IsZero() || len(raw) == 0 || len(raw) > MaxArgsBytes {
		return LeaveArgs{}, apperr.ErrInvalidArgument
	}

	var fields map[string]json.RawMessage

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&fields); err != nil || len(fields) != 1 {
		return LeaveArgs{}, apperr.ErrInvalidArgument
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return LeaveArgs{}, apperr.ErrInvalidArgument
	}
	var args LeaveArgs
	dateValue, ok := fields["date"]
	if !ok || json.Unmarshal(dateValue, &args.Date) != nil {
		return LeaveArgs{}, apperr.ErrInvalidArgument
	}

	date, err := time.ParseInLocation(
		time.DateOnly, args.Date, leaveLocation,
	)
	if err != nil {
		return LeaveArgs{}, apperr.ErrInvalidArgument
	}

	localNow := now.In(leaveLocation)
	today := time.Date(
		localNow.Year(), localNow.Month(), localNow.Day(),
		0, 0, 0, 0, leaveLocation,
	)

	if date.Before(today) {
		return LeaveArgs{}, apperr.ErrInvalidArgument
	}

	return args, nil
}
