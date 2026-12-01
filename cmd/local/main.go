// Command local は tempestas をローカルで動かす HTTP サーバー。
// Lambda（cmd/api）と同じ handler.New の http.Handler に、Open-Meteo のクライアントと
// DynamoDB Local を使うキャッシュを組み立てて渡し、デプロイの前にアダプタのつなぎ込みを確かめられるようにする。
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/posiposi/tempestas/internal/adapter/dynamostore"
	"github.com/posiposi/tempestas/internal/adapter/handler"
	"github.com/posiposi/tempestas/internal/adapter/openmeteo"
	"github.com/posiposi/tempestas/internal/usecase"
)

// listenAddr は api/openapi.yaml の servers（http://localhost:8080）に合わせる。
const listenAddr = ":8080"

const shutdownTimeout = 10 * time.Second

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("local server stopped with error", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dynamoDBClient := newDynamoDBClient(cfg.dynamoDBEndpoint)
	if err := ensureTable(ctx, dynamoDBClient, cfg.tableName); err != nil {
		return err
	}

	getDailyForecast := usecase.NewGetDailyForecast(
		dynamostore.NewForecastCache(dynamoDBClient, cfg.tableName, time.Now),
		openmeteo.NewClient(openmeteo.DefaultBaseURL, openmeteo.DefaultTimeout),
		logger,
	)
	server := &http.Server{
		Addr:              listenAddr,
		Handler:           handler.New(getDailyForecast, time.Now, logger),
		ReadHeaderTimeout: 5 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- server.ListenAndServe() }()
	logger.Info("local server started", "addr", listenAddr, "dynamoDBEndpoint", cfg.dynamoDBEndpoint, "tableName", cfg.tableName)

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}
	// shutdown を待つ間に2回目のシグナルを受けたら、既定の動作ですぐに終了させる。
	stop()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	logger.Info("local server stopped")
	return nil
}

// newDynamoDBClient は endpoint の DynamoDB Local に接続するクライアントを返す。
// DynamoDB Local はクレデンシャルを検証しないため、ダミーの値を使う
// （ホストの SSO の認証情報を開発用コンテナに持ち込まなくて済むようにするため）。
func newDynamoDBClient(endpoint string) *dynamodb.Client {
	return dynamodb.New(dynamodb.Options{
		Region:       "ap-northeast-1",
		BaseEndpoint: aws.String(endpoint),
		Credentials:  credentials.NewStaticCredentialsProvider("dummy", "dummy", ""),
	})
}
