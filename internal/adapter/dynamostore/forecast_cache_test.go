package dynamostore_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	tcdynamodb "github.com/testcontainers/testcontainers-go/modules/dynamodb"

	"github.com/posiposi/tempestas/internal/adapter/dynamostore"
	"github.com/posiposi/tempestas/internal/domain"
)

// dynamoDBLocalImage は docker-compose.yml の dynamodb-local と同じバージョンにそろえる。
const dynamoDBLocalImage = "amazon/dynamodb-local:3.3.2"

// JST では 2026-11-23 12:00。
var testNow = time.Date(2026, 11, 23, 3, 0, 0, 0, time.UTC)

var (
	testClient   *dynamodb.Client
	tableCounter atomic.Int64
)

func TestMain(m *testing.M) {
	os.Exit(runTests(m))
}

func runTests(m *testing.M) int {
	ctx := context.Background()
	ctr, err := tcdynamodb.Run(ctx, dynamoDBLocalImage, tcdynamodb.WithDisableTelemetry())
	if ctr != nil {
		defer func() {
			if err := ctr.Terminate(context.Background()); err != nil {
				log.Printf("terminate DynamoDB Local: %v", err)
			}
		}()
	}
	if err != nil {
		log.Printf("run DynamoDB Local: %v", err)
		return 1
	}
	endpoint, err := ctr.ConnectionString(ctx)
	if err != nil {
		log.Printf("get DynamoDB Local endpoint: %v", err)
		return 1
	}
	testClient = dynamodb.New(dynamodb.Options{
		Region:       "ap-northeast-1",
		BaseEndpoint: aws.String("http://" + endpoint),
		Credentials:  credentials.NewStaticCredentialsProvider("dummy", "dummy", ""),
	})
	return m.Run()
}

// createTable はテストごとに別のテーブルを作り、その名前を返す。
// キーは本番のテーブル weather-notify と同じ。
func createTable(t *testing.T) string {
	t.Helper()
	name := fmt.Sprintf("weather-notify-%d", tableCounter.Add(1))
	_, err := testClient.CreateTable(context.Background(), &dynamodb.CreateTableInput{
		TableName: aws.String(name),
		AttributeDefinitions: []types.AttributeDefinition{
			{AttributeName: aws.String("PK"), AttributeType: types.ScalarAttributeTypeS},
			{AttributeName: aws.String("SK"), AttributeType: types.ScalarAttributeTypeS},
		},
		KeySchema: []types.KeySchemaElement{
			{AttributeName: aws.String("PK"), KeyType: types.KeyTypeHash},
			{AttributeName: aws.String("SK"), KeyType: types.KeyTypeRange},
		},
		BillingMode: types.BillingModePayPerRequest,
	})
	if err != nil {
		t.Fatalf("CreateTable returned error: %v", err)
	}
	return name
}

func newCache(tableName string) *dynamostore.ForecastCache {
	return newCacheAt(tableName, testNow)
}

// newCacheAt は現在時刻を now に固定した ForecastCache を返す。
func newCacheAt(tableName string, now time.Time) *dynamostore.ForecastCache {
	return dynamostore.NewForecastCache(testClient, tableName, func() time.Time { return now })
}

func locationAndDate(t *testing.T) (domain.Location, domain.ForecastDate) {
	t.Helper()
	loc, err := domain.NewLocation("tokyo")
	if err != nil {
		t.Fatalf("NewLocation returned error: %v", err)
	}
	date, err := domain.NewForecastDate("2026-11-25", testNow)
	if err != nil {
		t.Fatalf("NewForecastDate returned error: %v", err)
	}
	return loc, date
}

func newForecast(t *testing.T, weather string, maxCelsius, minCelsius float64, precipPercent int) domain.Forecast {
	t.Helper()
	loc, date := locationAndDate(t)
	w, err := domain.NewWeather(weather)
	if err != nil {
		t.Fatalf("NewWeather returned error: %v", err)
	}
	maxTemp, err := domain.NewTemperature(maxCelsius)
	if err != nil {
		t.Fatalf("NewTemperature returned error: %v", err)
	}
	minTemp, err := domain.NewTemperature(minCelsius)
	if err != nil {
		t.Fatalf("NewTemperature returned error: %v", err)
	}
	precip, err := domain.NewPrecipitationProbability(precipPercent)
	if err != nil {
		t.Fatalf("NewPrecipitationProbability returned error: %v", err)
	}
	f, err := domain.NewForecast(loc, date, w, maxTemp, minTemp, precip)
	if err != nil {
		t.Fatalf("NewForecast returned error: %v", err)
	}
	return f
}

func getRawItem(t *testing.T, tableName string) map[string]types.AttributeValue {
	t.Helper()
	out, err := testClient.GetItem(context.Background(), &dynamodb.GetItemInput{
		TableName: aws.String(tableName),
		Key: map[string]types.AttributeValue{
			"PK": &types.AttributeValueMemberS{Value: "LOC#tokyo"},
			"SK": &types.AttributeValueMemberS{Value: "DATE#2026-11-25"},
		},
	})
	if err != nil {
		t.Fatalf("GetItem returned error: %v", err)
	}
	if out.Item == nil {
		t.Fatal("item is not saved")
	}
	return out.Item
}

func putRawItem(t *testing.T, tableName string, item map[string]types.AttributeValue) {
	t.Helper()
	_, err := testClient.PutItem(context.Background(), &dynamodb.PutItemInput{
		TableName: aws.String(tableName),
		Item:      item,
	})
	if err != nil {
		t.Fatalf("PutItem returned error: %v", err)
	}
}

func TestForecastCache_SaveAndGet(t *testing.T) {
	ctx := context.Background()
	cache := newCache(createTable(t))
	loc, date := locationAndDate(t)
	want := newForecast(t, "rain", 18.2, 9.5, 40)

	if err := cache.Save(ctx, want); err != nil {
		t.Fatalf("Save returned error: %v", err)
	}
	got, err := cache.GetByLocationAndDate(ctx, loc, date)
	if err != nil {
		t.Fatalf("GetByLocationAndDate returned error: %v", err)
	}

	if got == nil {
		t.Fatal("GetByLocationAndDate returned nil, want the saved forecast")
	}
	if *got != want {
		t.Errorf("GetByLocationAndDate = %+v, want %+v", *got, want)
	}
}

func TestForecastCache_GetByLocationAndDate_NotCached(t *testing.T) {
	cache := newCache(createTable(t))
	loc, date := locationAndDate(t)

	got, err := cache.GetByLocationAndDate(context.Background(), loc, date)

	if err != nil {
		t.Fatalf("GetByLocationAndDate returned error: %v", err)
	}
	if got != nil {
		t.Errorf("GetByLocationAndDate = %+v, want nil", *got)
	}
}

func TestForecastCache_GetByLocationAndDate_BeforeExpiry(t *testing.T) {
	ctx := context.Background()
	tableName := createTable(t)
	loc, date := locationAndDate(t)
	want := newForecast(t, "rain", 18.2, 9.5, 40)
	if err := newCache(tableName).Save(ctx, want); err != nil {
		t.Fatalf("Save returned error: %v", err)
	}

	got, err := newCacheAt(tableName, testNow.Add(3*time.Hour-time.Second)).GetByLocationAndDate(ctx, loc, date)

	if err != nil {
		t.Fatalf("GetByLocationAndDate returned error: %v", err)
	}
	if got == nil || *got != want {
		t.Errorf("GetByLocationAndDate = %v, want %+v", got, want)
	}
}

// TestForecastCache_GetByLocationAndDate_Expired は、DynamoDB の TTL がまだ消していない期限切れのアイテムを
// キャッシュにないものとして扱うことを確かめる（TTL は期限が来てもすぐには消さないため）。
func TestForecastCache_GetByLocationAndDate_Expired(t *testing.T) {
	ctx := context.Background()
	tableName := createTable(t)
	loc, date := locationAndDate(t)
	if err := newCache(tableName).Save(ctx, newForecast(t, "rain", 18.2, 9.5, 40)); err != nil {
		t.Fatalf("Save returned error: %v", err)
	}

	// 期限ちょうどと期限後
	for _, elapsed := range []time.Duration{3 * time.Hour, 4 * time.Hour} {
		got, err := newCacheAt(tableName, testNow.Add(elapsed)).GetByLocationAndDate(ctx, loc, date)

		if err != nil {
			t.Fatalf("%v after save: GetByLocationAndDate returned error: %v", elapsed, err)
		}
		if got != nil {
			t.Errorf("%v after save: GetByLocationAndDate = %+v, want nil", elapsed, *got)
		}
	}
	getRawItem(t, tableName) // アイテム自体はまだ残っている
}

func TestForecastCache_Save_Overwrites(t *testing.T) {
	ctx := context.Background()
	cache := newCache(createTable(t))
	loc, date := locationAndDate(t)
	want := newForecast(t, "clear", 20.0, 12.0, 0)

	if err := cache.Save(ctx, newForecast(t, "rain", 18.2, 9.5, 40)); err != nil {
		t.Fatalf("Save returned error: %v", err)
	}
	if err := cache.Save(ctx, want); err != nil {
		t.Fatalf("Save returned error: %v", err)
	}
	got, err := cache.GetByLocationAndDate(ctx, loc, date)
	if err != nil {
		t.Fatalf("GetByLocationAndDate returned error: %v", err)
	}

	if got == nil {
		t.Fatal("GetByLocationAndDate returned nil, want the last saved forecast")
	}
	if *got != want {
		t.Errorf("GetByLocationAndDate = %+v, want %+v", *got, want)
	}
}

// TestForecastCache_Save_ItemAttributes は CLAUDE.md の「DynamoDB」節に書いたアイテムの形で保存することを確かめる。
// expiresAt は注入した現在時刻の3時間後になる。
func TestForecastCache_Save_ItemAttributes(t *testing.T) {
	tableName := createTable(t)
	cache := newCache(tableName)

	if err := cache.Save(context.Background(), newForecast(t, "rain", 18.2, 9.5, 40)); err != nil {
		t.Fatalf("Save returned error: %v", err)
	}
	item := getRawItem(t, tableName)

	wantS := map[string]string{
		"PK":       "LOC#tokyo",
		"SK":       "DATE#2026-11-25",
		"location": "tokyo",
		"date":     "2026-11-25",
		"weather":  "rain",
	}
	for name, want := range wantS {
		v, ok := item[name].(*types.AttributeValueMemberS)
		if !ok {
			t.Errorf("attribute %s = %#v, want S %q", name, item[name], want)
			continue
		}
		if v.Value != want {
			t.Errorf("attribute %s = %q, want %q", name, v.Value, want)
		}
	}
	wantN := map[string]string{
		"maxTemperature":           "18.2",
		"minTemperature":           "9.5",
		"precipitationProbability": "40",
		"expiresAt":                fmt.Sprint(testNow.Add(3 * time.Hour).Unix()),
	}
	for name, want := range wantN {
		v, ok := item[name].(*types.AttributeValueMemberN)
		if !ok {
			t.Errorf("attribute %s = %#v, want N %s", name, item[name], want)
			continue
		}
		if v.Value != want {
			t.Errorf("attribute %s = %s, want %s", name, v.Value, want)
		}
	}
	if len(item) != len(wantS)+len(wantN) {
		t.Errorf("item has %d attributes, want %d: %v", len(item), len(wantS)+len(wantN), item)
	}
}

func TestForecastCache_GetByLocationAndDate_InvalidItem(t *testing.T) {
	tests := []struct {
		name string
		// override は正しいアイテムの属性を上書きする。
		override  map[string]types.AttributeValue
		domainErr error
	}{
		{
			name:      "定義されていない天気",
			override:  map[string]types.AttributeValue{"weather": &types.AttributeValueMemberS{Value: "sunny"}},
			domainErr: domain.ErrInvalidWeather,
		},
		{
			name:      "範囲外の降水確率",
			override:  map[string]types.AttributeValue{"precipitationProbability": &types.AttributeValueMemberN{Value: "101"}},
			domainErr: domain.ErrPrecipitationProbabilityOutOfRange,
		},
		{
			name:      "最高気温が最低気温より低い",
			override:  map[string]types.AttributeValue{"maxTemperature": &types.AttributeValueMemberN{Value: "5"}},
			domainErr: domain.ErrInvertedTemperatureRange,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tableName := createTable(t)
			cache := newCache(tableName)
			loc, date := locationAndDate(t)
			if err := cache.Save(context.Background(), newForecast(t, "rain", 18.2, 9.5, 40)); err != nil {
				t.Fatalf("Save returned error: %v", err)
			}
			item := getRawItem(t, tableName)
			for name, v := range tt.override {
				item[name] = v
			}
			putRawItem(t, tableName, item)

			got, err := cache.GetByLocationAndDate(context.Background(), loc, date)

			if !errors.Is(err, dynamostore.ErrInvalidItem) {
				t.Fatalf("GetByLocationAndDate error = %v, want ErrInvalidItem", err)
			}
			// ハンドラが外部 API の失敗などと取り違えないよう、ドメインのエラーは errors.Is で判別できないようにする。
			if errors.Is(err, tt.domainErr) {
				t.Errorf("GetByLocationAndDate error = %v, want not to wrap %v", err, tt.domainErr)
			}
			if got != nil {
				t.Errorf("GetByLocationAndDate = %+v, want nil", *got)
			}
		})
	}
}

func TestForecastCache_TableNotFound(t *testing.T) {
	cache := newCache("weather-notify-not-found")
	loc, date := locationAndDate(t)

	t.Run("GetByLocationAndDate", func(t *testing.T) {
		got, err := cache.GetByLocationAndDate(context.Background(), loc, date)
		if err == nil {
			t.Fatal("GetByLocationAndDate returned nil error, want an error")
		}
		if got != nil {
			t.Errorf("GetByLocationAndDate = %+v, want nil", *got)
		}
	})
	t.Run("Save", func(t *testing.T) {
		if err := cache.Save(context.Background(), newForecast(t, "rain", 18.2, 9.5, 40)); err == nil {
			t.Error("Save returned nil error, want an error")
		}
	})
}
