// Command api は tempestas の Lambda エントリポイント。
// API Gateway（HTTP API, ペイロード形式 2.0）からのイベントを、
// aws-lambda-go-api-proxy で http.Handler へのリクエストに変換する。
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/awslabs/aws-lambda-go-api-proxy/httpadapter"

	"github.com/posiposi/tempestas/internal/adapter/handler"
	"github.com/posiposi/tempestas/internal/domain"
)

// notAssembledForecaster は本物のアダプタを組み立てるまでの仮のユースケースで、常にエラー（500）を返す。
type notAssembledForecaster struct{}

func (notAssembledForecaster) Execute(context.Context, domain.Location, domain.ForecastDate) (domain.Forecast, error) {
	return domain.Forecast{}, errors.New("forecaster is not assembled yet")
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	adapter := httpadapter.NewV2(handler.New(notAssembledForecaster{}, time.Now, logger))
	lambda.Start(adapter.ProxyWithContext)
}
