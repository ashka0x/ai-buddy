package actions

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ashka0x/ai-buddy/backend/internal/apperr"
)

func TestParseLeaveArgsAcceptsCalendarDates(t *testing.T) {
	now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	for _, date := range []string{"2026-11-16", "2026-11-17", "2027-01-01", "2028-02-29"} {
		t.Run(date, func(t *testing.T) {
			got, err := ParseLeaveArgs(json.RawMessage(` {"date":"`+date+`"} `), now)
			if err != nil || got.Date != date {
				t.Fatalf("got %+v, %v; want date %s", got, err, date)
			}
		})
	}
}

func TestParseLeaveArgsRejectsInvalidInput(t *testing.T) {
	now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"whitespace", " \n\t"},
		{"null", `null`},
		{"array", `[]`},
		{"string", `"2026-12-01"`},
		{"boolean", `true`},
		{"malformed", `{"date":`},
		{"trailing object", `{"date":"2026-12-01"} {}`},
		{"trailing null", `{"date":"2026-12-01"} null`},
		{"trailing garbage", `{"date":"2026-12-01"} x`},
		{"missing date", `{}`},
		{"wrong field case", `{"Date":"2026-12-01"}`},
		{"empty date", `{"date":""}`},
		{"null date", `{"date":null}`},
		{"numeric date", `{"date":20261201}`},
		{"past", `{"date":"2026-11-15"}`},
		{"invalid day", `{"date":"2026-11-31"}`},
		{"non leap year", `{"date":"2027-02-29"}`},
		{"invalid month", `{"date":"2026-13-01"}`},
		{"unpadded month", `{"date":"2026-1-01"}`},
		{"unpadded day", `{"date":"2026-12-1"}`},
		{"timestamp", `{"date":"2026-12-01T00:00:00+03:00"}`},
		{"surrounding spaces", `{"date":" 2026-12-01 "}`},
		{"type", `{"date":"2026-12-01","type":"day_off"}`},
		{"comment", `{"date":"2026-12-01","comment":"test"}`},
		{"date range", `{"date_from":"2026-12-01","date_to":"2026-12-02"}`},
		{"spoofed user", `{"date":"2026-12-01","user_id":"other"}`},
		{"oversized", `{"date":"2026-12-01"}` + strings.Repeat(" ", MaxArgsBytes)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseLeaveArgs(json.RawMessage(tc.raw), now)
			if !errors.Is(err, apperr.ErrInvalidArgument) || got != (LeaveArgs{}) {
				t.Fatalf("got %+v, %v; want empty args and invalid argument", got, err)
			}
		})
	}
	if got, err := ParseLeaveArgs(json.RawMessage(`{"date":"2026-12-01"}`), time.Time{}); !errors.Is(err, apperr.ErrInvalidArgument) || got != (LeaveArgs{}) {
		t.Fatalf("zero clock: got %+v, %v", got, err)
	}
}

func TestParseLeaveArgsUsesMoscowMidnight(t *testing.T) {
	for _, tc := range []struct {
		name, now, date string
		valid           bool
	}{
		{"before midnight", "2026-11-16T20:59:59.999999999Z", "2026-11-16", true},
		{"at midnight yesterday", "2026-11-16T21:00:00Z", "2026-11-16", false},
		{"at midnight today", "2026-11-16T21:00:00Z", "2026-11-17", true},
		{"equivalent negative offset", "2026-11-16T16:00:00-05:00", "2026-11-16", false},
		{"year boundary yesterday", "2026-12-31T21:00:00Z", "2026-12-31", false},
		{"year boundary today", "2026-12-31T21:00:00Z", "2027-01-01", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now, err := time.Parse(time.RFC3339Nano, tc.now)
			if err != nil {
				t.Fatal(err)
			}
			got, err := ParseLeaveArgs(json.RawMessage(`{"date":"`+tc.date+`"}`), now)
			if tc.valid {
				if err != nil || got.Date != tc.date {
					t.Fatalf("got %+v, %v; want date %s", got, err, tc.date)
				}
			} else if !errors.Is(err, apperr.ErrInvalidArgument) || got != (LeaveArgs{}) {
				t.Fatalf("got %+v, %v; want rejection of yesterday", got, err)
			}
		})
	}
}
