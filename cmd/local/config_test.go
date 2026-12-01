package main

import (
	"strings"
	"testing"
)

func envFrom(env map[string]string) func(string) string {
	return func(key string) string { return env[key] }
}

func TestLoadConfig(t *testing.T) {
	got, err := loadConfig(envFrom(map[string]string{
		"DYNAMODB_ENDPOINT":   "http://dynamodb-local:8000",
		"DYNAMODB_TABLE_NAME": "weather-notify",
	}))
	if err != nil {
		t.Fatalf("loadConfig returned error: %v", err)
	}
	want := config{dynamoDBEndpoint: "http://dynamodb-local:8000", tableName: "weather-notify"}
	if got != want {
		t.Errorf("loadConfig() = %+v, want %+v", got, want)
	}
}

// 必須の環境変数が未設定または空のときは、どの変数が足りないかをエラーで示す。
func TestLoadConfig_MissingRequired(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		missing []string
	}{
		{
			name:    "DYNAMODB_ENDPOINT が空",
			env:     map[string]string{"DYNAMODB_ENDPOINT": "", "DYNAMODB_TABLE_NAME": "weather-notify"},
			missing: []string{"DYNAMODB_ENDPOINT"},
		},
		{
			name:    "DYNAMODB_TABLE_NAME が空",
			env:     map[string]string{"DYNAMODB_ENDPOINT": "http://dynamodb-local:8000", "DYNAMODB_TABLE_NAME": ""},
			missing: []string{"DYNAMODB_TABLE_NAME"},
		},
		{
			name:    "どちらも未設定",
			env:     map[string]string{},
			missing: []string{"DYNAMODB_ENDPOINT", "DYNAMODB_TABLE_NAME"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadConfig(envFrom(tt.env))
			if err == nil {
				t.Fatal("loadConfig returned nil error, want error")
			}
			for _, key := range tt.missing {
				if !strings.Contains(err.Error(), key) {
					t.Errorf("loadConfig() error = %q, want to mention %s", err, key)
				}
			}
		})
	}
}
