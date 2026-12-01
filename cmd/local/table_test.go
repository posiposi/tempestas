package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"sync/atomic"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	tcdynamodb "github.com/testcontainers/testcontainers-go/modules/dynamodb"
)

// dynamoDBLocalImage は docker-compose.yml の dynamodb-local と同じバージョンにそろえる。
const dynamoDBLocalImage = "amazon/dynamodb-local:3.3.2"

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
	testClient = newDynamoDBClient("http://" + endpoint)
	return m.Run()
}

func uniqueTableName() string {
	return fmt.Sprintf("weather-notify-%d", tableCounter.Add(1))
}

func TestEnsureTable_CreatesTable(t *testing.T) {
	ctx := context.Background()
	name := uniqueTableName()

	if err := ensureTable(ctx, testClient, name); err != nil {
		t.Fatalf("ensureTable returned error: %v", err)
	}

	out, err := testClient.DescribeTable(ctx, &dynamodb.DescribeTableInput{TableName: aws.String(name)})
	if err != nil {
		t.Fatalf("DescribeTable returned error: %v", err)
	}
	keys := map[string]types.KeyType{}
	for _, k := range out.Table.KeySchema {
		keys[aws.ToString(k.AttributeName)] = k.KeyType
	}
	if keys["PK"] != types.KeyTypeHash || keys["SK"] != types.KeyTypeRange || len(keys) != 2 {
		t.Errorf("key schema = %v, want PK (HASH) and SK (RANGE)", keys)
	}
}

// DynamoDB Local を再起動せずに make run をやり直したときも、既存のテーブルをそのまま使って起動できる。
func TestEnsureTable_AlreadyExists(t *testing.T) {
	ctx := context.Background()
	name := uniqueTableName()
	if err := ensureTable(ctx, testClient, name); err != nil {
		t.Fatalf("first ensureTable returned error: %v", err)
	}
	item := map[string]types.AttributeValue{
		"PK": &types.AttributeValueMemberS{Value: "LOC#tokyo"},
		"SK": &types.AttributeValueMemberS{Value: "DATE#2026-11-25"},
	}
	if _, err := testClient.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(name), Item: item}); err != nil {
		t.Fatalf("PutItem returned error: %v", err)
	}

	if err := ensureTable(ctx, testClient, name); err != nil {
		t.Fatalf("second ensureTable returned error: %v", err)
	}

	out, err := testClient.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String(name),
		Key:       item,
	})
	if err != nil {
		t.Fatalf("GetItem returned error: %v", err)
	}
	if out.Item == nil {
		t.Error("item was lost, want the existing table to be kept")
	}
}

func TestEnsureTable_CreateFailed(t *testing.T) {
	// テーブル名は3文字以上なので、作成は ValidationException で失敗する。
	if err := ensureTable(context.Background(), testClient, "ab"); err == nil {
		t.Error("ensureTable returned nil error, want error")
	}
}
