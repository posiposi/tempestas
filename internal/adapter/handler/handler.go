// Package handler は tempestas の HTTP ハンドラを提供する。
// Lambda（cmd/api）とローカルサーバー（cmd/local）の両方から同じ http.Handler を使うため、
// Lambda 固有の処理はここに入れない。
package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/posiposi/tempestas/internal/domain"
	"github.com/posiposi/tempestas/internal/usecase"
)

// forecaster はハンドラが使うユースケース（usecase.GetDailyForecast）。
// ハンドラを具体的な型に依存させず、テストでmockに差し替えるため、使う側のこのパッケージに定義する。
type forecaster interface {
	Execute(ctx context.Context, location domain.Location, date domain.ForecastDate) (domain.Forecast, error)
}

// New は API のルーティングを設定した http.Handler を返す。
// now は date を省略したときの当日の決定と、date の範囲の検証に使う。
// 500 と 502 を返すときは、元のエラーを logger にエラーレベルで出力する。
// どの引数にも nil は渡せない。
func New(f forecaster, now func() time.Time, logger *slog.Logger) http.Handler {
	h := &weatherHandler{forecaster: f, now: now, logger: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /weather", h.getWeather)
	return mux
}

type weatherHandler struct {
	forecaster forecaster
	now        func() time.Time
	logger     *slog.Logger
}

type forecastResponse struct {
	Location                 string              `json:"location"`
	Date                     string              `json:"date"`
	Weather                  string              `json:"weather"`
	Temperature              temperatureResponse `json:"temperature"`
	PrecipitationProbability int                 `json:"precipitationProbability"`
}

type temperatureResponse struct {
	Max float64 `json:"max"`
	Min float64 `json:"min"`
}

type errorResponse struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// 利用者に返す message は固定の文言にし、内部のエラーの詳細を含めない。
var (
	invalidLocationResponse = errorResponse{Code: "INVALID_LOCATION", Message: "unsupported location"}
	invalidDateResponse     = errorResponse{Code: "INVALID_DATE", Message: "date must be YYYY-MM-DD between today and 6 days later (JST)"}
	badGatewayResponse      = errorResponse{Code: "BAD_GATEWAY", Message: "failed to fetch forecast"}
	internalErrorResponse   = errorResponse{Code: "INTERNAL_SERVER_ERROR", Message: "internal server error"}
)

func (h *weatherHandler) getWeather(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	query := r.URL.Query()

	// 同じパラメータが複数あるとどれを使うか決められないため、先頭の値を使わずに不正なリクエストとして扱う。
	locationValues := query["location"]
	if len(locationValues) != 1 {
		writeJSON(w, http.StatusBadRequest, invalidLocationResponse)
		return
	}
	location, err := domain.NewLocation(locationValues[0])
	if err != nil {
		writeJSON(w, http.StatusBadRequest, invalidLocationResponse)
		return
	}

	now := h.now()
	date := domain.TodayForecastDate(now)
	// `?date=` のように値が空でも、省略とはみなさず不正な日付として扱う。
	if dateValues, ok := query["date"]; ok {
		if len(dateValues) != 1 {
			writeJSON(w, http.StatusBadRequest, invalidDateResponse)
			return
		}
		date, err = domain.NewForecastDate(dateValues[0], now)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, invalidDateResponse)
			return
		}
	}

	forecast, err := h.forecaster.Execute(ctx, location, date)
	if err != nil {
		// 外部 API の値がドメインの検証を通らない場合は ErrFetchFailed とドメインのエラーの両方を包んでいるため、
		// 利用者の入力のエラー（400）と取り違えないよう ErrFetchFailed だけで判定する。
		if errors.Is(err, usecase.ErrFetchFailed) {
			h.logger.ErrorContext(ctx, "failed to fetch forecast",
				"location", location.Code(), "date", date.String(), "error", err)
			writeJSON(w, http.StatusBadGateway, badGatewayResponse)
			return
		}
		h.logger.ErrorContext(ctx, "failed to get forecast",
			"location", location.Code(), "date", date.String(), "error", err)
		writeJSON(w, http.StatusInternalServerError, internalErrorResponse)
		return
	}

	writeJSON(w, http.StatusOK, forecastResponse{
		Location: forecast.Location().Code(),
		Date:     forecast.Date().String(),
		Weather:  forecast.Weather().String(),
		Temperature: temperatureResponse{
			Max: forecast.MaxTemperature().Celsius(),
			Min: forecast.MinTemperature().Celsius(),
		},
		PrecipitationProbability: forecast.PrecipitationProbability().Percent(),
	})
}

// writeJSON はこのパッケージのレスポンスの型だけを受け取り、それらは JSON への変換に失敗しないため、
// 変換のエラーは扱わない。
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
