// Package dynamostore は DynamoDB のテーブル weather-notify を使う、ユースケースのポートの実装を提供する。
// 次のフェーズで購読情報を同じテーブルに入れるときも、別の層は作らずこのパッケージに実装を足す。
// アイテムの形とドメインの値との相互変換はこのパッケージに閉じ込め、ユースケースとドメインは保存方法を知らない。
package dynamostore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/posiposi/tempestas/internal/domain"
	"github.com/posiposi/tempestas/internal/usecase"
)

// ErrInvalidItem はテーブルから読み込んだアイテムが予報として読めないときに返すエラー。
// 属性の型が違う場合や、値がドメインの検証を通らない場合を含む。
// 原因のドメインのエラーはメッセージにだけ含め、errors.Is では判別できないようにする
// （外部 API から受け取った値の検証エラーと区別するため）。
var ErrInvalidItem = errors.New("invalid forecast item")

// forecastTTL はキャッシュした予報を保持する時間。取得からこの時間が経つと TTL で消える。
const forecastTTL = 3 * time.Hour

var _ usecase.ForecastCache = (*ForecastCache)(nil)

// ForecastCache は DynamoDB に天気予報をキャッシュする usecase.ForecastCache の実装。
// 並行に呼んでも安全。
type ForecastCache struct {
	client    *dynamodb.Client
	tableName string
	now       func() time.Time
}

// NewForecastCache は client で tableName のテーブルを読み書きする ForecastCache を返す。
// now は現在時刻を返す関数で、保存した予報の期限（expiresAt）の計算に使う。本番では time.Now を渡す。
// どの引数にも nil や空文字は渡せない。
func NewForecastCache(client *dynamodb.Client, tableName string, now func() time.Time) *ForecastCache {
	return &ForecastCache{client: client, tableName: tableName, now: now}
}

// GetByLocationAndDate は location の date の予報を GetItem で読み込む。
// キャッシュにない場合と、期限（expiresAt）が now 以前の場合は nil, nil を返す。
// DynamoDB の TTL は期限が来てもすぐにはアイテムを消さないため、期限はここでも確かめる。
// 返す予報の地域と日付は引数の location と date で、アイテムの location / date 属性は使わない。
// アイテムが予報として読めない場合は ErrInvalidItem を包んだエラーを返す。
func (c *ForecastCache) GetByLocationAndDate(ctx context.Context, location domain.Location, date domain.ForecastDate) (*domain.Forecast, error) {
	out, err := c.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String(c.tableName),
		Key:       forecastKey(location, date),
	})
	if err != nil {
		return nil, fmt.Errorf("get forecast item: %w", err)
	}
	if out.Item == nil {
		return nil, nil
	}
	var item forecastItem
	if err := attributevalue.UnmarshalMap(out.Item, &item); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidItem, err)
	}
	if !c.now().Before(time.Unix(item.ExpiresAt, 0)) {
		return nil, nil
	}
	forecast, err := item.toForecast(location, date)
	if err != nil {
		return nil, fmt.Errorf("%w: %s %s: %v", ErrInvalidItem, location.Code(), date, err)
	}
	return &forecast, nil
}

// Save は forecast を PutItem で保存する。同じ地域と日付のアイテムがあれば上書きする。
// expiresAt（TTL 属性）は now の3時間後にする。
func (c *ForecastCache) Save(ctx context.Context, forecast domain.Forecast) error {
	item, err := attributevalue.MarshalMap(newForecastItem(forecast, c.now().Add(forecastTTL)))
	if err != nil {
		return fmt.Errorf("marshal forecast item: %w", err)
	}
	if _, err := c.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(c.tableName),
		Item:      item,
	}); err != nil {
		return fmt.Errorf("put forecast item: %w", err)
	}
	return nil
}

// forecastItem はテーブルに保存する予報のアイテム。属性は CLAUDE.md の「DynamoDB」節のとおり。
type forecastItem struct {
	PK                       string  `dynamodbav:"PK"`
	SK                       string  `dynamodbav:"SK"`
	Location                 string  `dynamodbav:"location"`
	Date                     string  `dynamodbav:"date"`
	Weather                  string  `dynamodbav:"weather"`
	MaxTemperature           float64 `dynamodbav:"maxTemperature"`
	MinTemperature           float64 `dynamodbav:"minTemperature"`
	PrecipitationProbability int     `dynamodbav:"precipitationProbability"`
	ExpiresAt                int64   `dynamodbav:"expiresAt"`
}

func newForecastItem(f domain.Forecast, expiresAt time.Time) forecastItem {
	return forecastItem{
		PK:                       partitionKey(f.Location()),
		SK:                       sortKey(f.Date()),
		Location:                 f.Location().Code(),
		Date:                     f.Date().String(),
		Weather:                  f.Weather().String(),
		MaxTemperature:           f.MaxTemperature().Celsius(),
		MinTemperature:           f.MinTemperature().Celsius(),
		PrecipitationProbability: f.PrecipitationProbability().Percent(),
		ExpiresAt:                expiresAt.Unix(),
	}
}

func (i forecastItem) toForecast(location domain.Location, date domain.ForecastDate) (domain.Forecast, error) {
	weather, err := domain.NewWeather(i.Weather)
	if err != nil {
		return domain.Forecast{}, fmt.Errorf("weather %q: %w", i.Weather, err)
	}
	maxTemp, err := domain.NewTemperature(i.MaxTemperature)
	if err != nil {
		return domain.Forecast{}, fmt.Errorf("maxTemperature: %w", err)
	}
	minTemp, err := domain.NewTemperature(i.MinTemperature)
	if err != nil {
		return domain.Forecast{}, fmt.Errorf("minTemperature: %w", err)
	}
	precip, err := domain.NewPrecipitationProbability(i.PrecipitationProbability)
	if err != nil {
		return domain.Forecast{}, fmt.Errorf("precipitationProbability: %w", err)
	}
	return domain.NewForecast(location, date, weather, maxTemp, minTemp, precip)
}

func forecastKey(location domain.Location, date domain.ForecastDate) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{
		"PK": &types.AttributeValueMemberS{Value: partitionKey(location)},
		"SK": &types.AttributeValueMemberS{Value: sortKey(date)},
	}
}

func partitionKey(location domain.Location) string { return "LOC#" + location.Code() }

func sortKey(date domain.ForecastDate) string { return "DATE#" + date.String() }
