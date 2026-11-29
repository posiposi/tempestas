package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/posiposi/tempestas/internal/adapter/handler"
	"github.com/posiposi/tempestas/internal/domain"
	"github.com/posiposi/tempestas/internal/usecase"
)

// JST では 2026-11-18 00:30。UTC と JST で日付が変わる時刻にして、当日を JST で決めていることを確かめる。
var handlerTestNow = time.Date(2026, 11, 17, 15, 30, 0, 0, time.UTC)

type fakeForecaster struct {
	forecast    domain.Forecast
	err         error
	called      bool
	gotLocation domain.Location
	gotDate     domain.ForecastDate
}

func (f *fakeForecaster) Execute(_ context.Context, location domain.Location, date domain.ForecastDate) (domain.Forecast, error) {
	f.called = true
	f.gotLocation = location
	f.gotDate = date
	return f.forecast, f.err
}

func forecastFixture(t *testing.T, locationCode, date string) domain.Forecast {
	t.Helper()
	location, err := domain.NewLocation(locationCode)
	if err != nil {
		t.Fatalf("NewLocation returned error: %v", err)
	}
	forecastDate, err := domain.NewForecastDate(date, handlerTestNow)
	if err != nil {
		t.Fatalf("NewForecastDate returned error: %v", err)
	}
	weather, err := domain.NewWeather("clear")
	if err != nil {
		t.Fatalf("NewWeather returned error: %v", err)
	}
	maxTemp, err := domain.NewTemperature(18.2)
	if err != nil {
		t.Fatalf("NewTemperature returned error: %v", err)
	}
	minTemp, err := domain.NewTemperature(9.5)
	if err != nil {
		t.Fatalf("NewTemperature returned error: %v", err)
	}
	precip, err := domain.NewPrecipitationProbability(10)
	if err != nil {
		t.Fatalf("NewPrecipitationProbability returned error: %v", err)
	}
	f, err := domain.NewForecast(location, forecastDate, weather, maxTemp, minTemp, precip)
	if err != nil {
		t.Fatalf("NewForecast returned error: %v", err)
	}
	return f
}

func serve(t *testing.T, f *fakeForecaster, target string) (*httptest.ResponseRecorder, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	h := handler.New(f, func() time.Time { return handlerTestNow }, logger)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec, &logs
}

func decodeJSON(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("response body is not JSON object: %v (body: %q)", err, body)
	}
	return got
}

func TestGetWeather(t *testing.T) {
	tests := []struct {
		name         string
		target       string
		forecastDate string
		wantLocation string
		wantDate     string
	}{
		{
			name:         "location と date を指定すると、その予報を返す",
			target:       "/weather?location=tokyo&date=2026-11-20",
			forecastDate: "2026-11-20",
			wantLocation: "tokyo",
			wantDate:     "2026-11-20",
		},
		{
			name:         "date を省略すると JST の当日の予報を求める",
			target:       "/weather?location=osaka",
			forecastDate: "2026-11-18",
			wantLocation: "osaka",
			wantDate:     "2026-11-18",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeForecaster{forecast: forecastFixture(t, tt.wantLocation, tt.forecastDate)}

			rec, _ := serve(t, f, tt.target)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
			}
			if got := rec.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q, want %q", got, "application/json")
			}
			if got := f.gotLocation.Code(); got != tt.wantLocation {
				t.Errorf("requested location = %q, want %q", got, tt.wantLocation)
			}
			if got := f.gotDate.String(); got != tt.wantDate {
				t.Errorf("requested date = %q, want %q", got, tt.wantDate)
			}
			want := map[string]any{
				"location":                 tt.wantLocation,
				"date":                     tt.wantDate,
				"weather":                  "clear",
				"temperature":              map[string]any{"max": 18.2, "min": 9.5},
				"precipitationProbability": float64(10),
			}
			if got := decodeJSON(t, rec.Body.Bytes()); !reflect.DeepEqual(got, want) {
				t.Errorf("body = %v, want %v", got, want)
			}
		})
	}
}

func TestGetWeather_InvalidRequest(t *testing.T) {
	tests := []struct {
		name        string
		targets     []string
		wantCode    string
		wantMessage string
	}{
		{
			name:        "対応していない location は 400",
			targets:     []string{"/weather?location=kyoto", "/weather?location=Tokyo"},
			wantCode:    "INVALID_LOCATION",
			wantMessage: "unsupported location",
		},
		{
			name:        "location を省略すると 400",
			targets:     []string{"/weather", "/weather?location=", "/weather?date=2026-11-18"},
			wantCode:    "INVALID_LOCATION",
			wantMessage: "unsupported location",
		},
		{
			name:        "location が複数あると、どれを使うか決められないので 400",
			targets:     []string{"/weather?location=tokyo&location=osaka", "/weather?location=tokyo&location=tokyo"},
			wantCode:    "INVALID_LOCATION",
			wantMessage: "unsupported location",
		},
		{
			name:        "date が複数あると、どれを使うか決められないので 400",
			targets:     []string{"/weather?location=tokyo&date=2026-11-18&date=2026-11-19", "/weather?location=tokyo&date=2026-11-18&date="},
			wantCode:    "INVALID_DATE",
			wantMessage: "date must be YYYY-MM-DD between today and 6 days later (JST)",
		},
		{
			name:        "date の形式が不正なら 400",
			targets:     []string{"/weather?location=tokyo&date=2026-11-1", "/weather?location=tokyo&date=2026/11/18"},
			wantCode:    "INVALID_DATE",
			wantMessage: "date must be YYYY-MM-DD between today and 6 days later (JST)",
		},
		{
			name:        "date の値が空なら省略とはみなさず 400",
			targets:     []string{"/weather?location=tokyo&date="},
			wantCode:    "INVALID_DATE",
			wantMessage: "date must be YYYY-MM-DD between today and 6 days later (JST)",
		},
		{
			name:        "date が予報できる範囲（JST の当日〜6日後）の外なら 400",
			targets:     []string{"/weather?location=tokyo&date=2026-11-17", "/weather?location=tokyo&date=2026-11-25"},
			wantCode:    "INVALID_DATE",
			wantMessage: "date must be YYYY-MM-DD between today and 6 days later (JST)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, target := range tt.targets {
				f := &fakeForecaster{}

				rec, _ := serve(t, f, target)

				if rec.Code != http.StatusBadRequest {
					t.Errorf("%s: status = %d, want %d", target, rec.Code, http.StatusBadRequest)
				}
				if got := rec.Header().Get("Content-Type"); got != "application/json" {
					t.Errorf("%s: Content-Type = %q, want %q", target, got, "application/json")
				}
				want := map[string]any{"code": tt.wantCode, "message": tt.wantMessage}
				if got := decodeJSON(t, rec.Body.Bytes()); !reflect.DeepEqual(got, want) {
					t.Errorf("%s: body = %v, want %v", target, got, want)
				}
				if f.called {
					t.Errorf("%s: usecase was called for invalid request", target)
				}
			}
		})
	}
}

func TestGetWeather_UsecaseError(t *testing.T) {
	tests := []struct {
		name        string
		errs        []error
		wantStatus  int
		wantCode    string
		wantMessage string
	}{
		{
			name: "外部 API の失敗は、ドメインのエラーを包んでいても 502",
			errs: []error{
				fmt.Errorf("%w: status 503", usecase.ErrFetchFailed),
				fmt.Errorf("%w: %w", usecase.ErrFetchFailed, domain.ErrInvalidDate),
				fmt.Errorf("%w: %w", usecase.ErrFetchFailed, domain.ErrInvalidLocation),
			},
			wantStatus:  http.StatusBadGateway,
			wantCode:    "BAD_GATEWAY",
			wantMessage: "failed to fetch forecast",
		},
		{
			name:        "それ以外のエラーは 500",
			errs:        []error{errors.New("cache read failed: secret detail")},
			wantStatus:  http.StatusInternalServerError,
			wantCode:    "INTERNAL_SERVER_ERROR",
			wantMessage: "internal server error",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, usecaseErr := range tt.errs {
				f := &fakeForecaster{err: usecaseErr}

				rec, logs := serve(t, f, "/weather?location=tokyo&date=2026-11-18")

				if rec.Code != tt.wantStatus {
					t.Errorf("%v: status = %d, want %d", usecaseErr, rec.Code, tt.wantStatus)
				}
				if got := rec.Header().Get("Content-Type"); got != "application/json" {
					t.Errorf("%v: Content-Type = %q, want %q", usecaseErr, got, "application/json")
				}
				want := map[string]any{"code": tt.wantCode, "message": tt.wantMessage}
				if got := decodeJSON(t, rec.Body.Bytes()); !reflect.DeepEqual(got, want) {
					t.Errorf("%v: body = %v, want %v", usecaseErr, got, want)
				}
				if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), usecaseErr.Error()) {
					t.Errorf("%v: want error-level log containing the original error, got %q", usecaseErr, logs)
				}
			}
		})
	}
}
