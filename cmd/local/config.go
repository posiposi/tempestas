package main

import (
	"fmt"
	"strings"
)

type config struct {
	dynamoDBEndpoint string
	tableName        string
}

// loadConfig は getenv（本番では os.Getenv）から設定を読み込む。
// 既定値は持たせず、未設定や空の変数があればまとめてエラーにする
// （接続先を取り違えたまま起動するより、起動時に気付けるようにするため）。
func loadConfig(getenv func(string) string) (config, error) {
	cfg := config{
		dynamoDBEndpoint: getenv("DYNAMODB_ENDPOINT"),
		tableName:        getenv("DYNAMODB_TABLE_NAME"),
	}
	var missing []string
	if cfg.dynamoDBEndpoint == "" {
		missing = append(missing, "DYNAMODB_ENDPOINT")
	}
	if cfg.tableName == "" {
		missing = append(missing, "DYNAMODB_TABLE_NAME")
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("required environment variables are not set: %s", strings.Join(missing, ", "))
	}
	return cfg, nil
}
