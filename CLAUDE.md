# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## プロジェクト概要

tempestas は、地域・日付を指定して天気予報を返すサーバーサイド専用のサービス（Go + AWS Lambda）。フロントエンドはなく、インフラはすべて Terraform で管理する。転職活動用のポートフォリオなので、**設計判断を説明しやすいこと**を重視する。機能を足すときは、なぜその方法を選んだのかをコードの構成やREADMEで説明できるようにする。

## 現在のフェーズ

- **MVPは `GET /weather` のみ。** 購読API、EventBridge（Scheduler とカスタムバス）、SQS、取得Lambda、通知Lambda、SES によるメール通知は次のフェーズで扱うため、頼まれない限り実装しない。完成形の通知フローは下記「通知フロー（次のフェーズ）」のとおり。
- 進め方はウォーキングスケルトン方式（下記「進め方」の Step 1〜7）。まず Hello World を本番環境までデプロイし、IAM・ビルド・デプロイの経路を確立してから中身を足す。
- 現時点では `cmd/api`（Lambda のエントリポイント。本物のアダプタはまだ組み立てておらず、常にエラーを返す仮のユースケースを渡しているので `GET /weather` は 500 を返す）、`internal/adapter/handler`（`GET /weather` のハンドラ。リクエストの検証とエラーから HTTP ステータスへの対応付け）、`cmd/local`（ローカル用の HTTP サーバー。本物のアダプタを組み立て、DynamoDB Local に接続する）、`make build`、`make run`、`terraform/envs/dev`（API Gateway + Lambda と DynamoDB テーブル `tempestas-dev-weather-notify` の定義。スロットリングは rate 5 / burst 10。Lambda の IAM ポリシーで許可する DynamoDB の操作はこのテーブルへの `GetItem` / `PutItem` だけ）、`internal/domain`（値オブジェクトとエンティティ `Forecast`）、`internal/usecase`（ユースケース `GetDailyForecast` と、ポート `ForecastCache` / `WeatherRepository`）、`internal/adapter/openmeteo`（`WeatherRepository` を実装する Open-Meteo のクライアント）、`internal/adapter/dynamostore`（`ForecastCache` を実装する DynamoDB のキャッシュ）のみ実装済み。Hello World は dev 環境にデプロイして疎通を確認済み（ハンドラを本実装したあとは未デプロイ）。下記のコマンドや構成のうち未実装のものは計画段階のもので、実装したら実際の内容に合わせてこのファイルを更新する。

## 進め方

本番環境まで通る最小構成を先に作り（ウォーキングスケルトン）、そこに中身を足していく。

1. **API仕様を決める**
   - `api/openapi.yaml` を作成する
   - 対応する地域コードと座標の一覧を決める
2. **Terraformの土台と Hello World のデプロイ**
   - `terraform/bootstrap` で state 用の S3 バケットを作成する
   - API Gateway（HTTP API）+ Lambda（固定のJSONを返すだけ）を構築する
   - `make build`（`GOOS=linux GOARCH=arm64`、`bootstrap` バイナリを生成）を整備する
   - curl で疎通を確認し、IAM・ビルド・デプロイの経路を確立する
3. **ドメインとユースケース（TDD）**
   - 値オブジェクト `Location`、`ForecastDate`（予報範囲のバリデーションを含む）、`Weather`、`Temperature`、`PrecipitationProbability` と、エンティティ `Forecast` を実装する（実装済み）
   - `GetDailyForecast` ユースケース：キャッシュがあれば返し、なければ取得して保存する
   - `ForecastCache` / `WeatherRepository` をインターフェースとして定義し、モックでテストする
4. **アダプタの実装**
   - Open-Meteo クライアント（タイムアウトを設定し、`httptest` でテスト）
   - DynamoDB のキャッシュ（testcontainers で結合テスト、TTL 属性を設定）
   - HTTP ハンドラ（バリデーションエラーは 400、外部APIのエラーは 502）
5. **組み立てと再デプロイ**
   - Terraform に DynamoDB テーブル（TTL 有効）と最小権限の IAM ポリシーを追加する
   - Hello World を本物のハンドラに差し替える
   - CloudWatch Logs で構造化ログを確認する
6. **CI/CD の整備**
   - PR 時：golangci-lint、テスト、`terraform fmt -check` / `validate` / `plan`
   - main へのマージ時：ビルドと `terraform apply`
   - AWS の認証は OIDC（IAM ロールを AssumeRole する）
7. **README の仕上げ**
   - 構成図と API 仕様へのリンク
   - 技術選定の理由（DynamoDB や Lambda を選んだ理由など）
   - ローカルでの起動手順（`docker compose up` → `make run`）
   - 今後の拡張予定（通知フロー）

## コマンド

```sh
docker compose up -d           # Swagger UI（http://localhost:8081、api/openapi.yaml を表示）と DynamoDB Local（http://localhost:8000）を起動
make run                       # 開発用コンテナで cmd/local の HTTP サーバーを起動（http://localhost:8080。Ctrl-C で停止）
make build                     # 開発用コンテナで GOOS=linux GOARCH=arm64 の bootstrap をビルドし、build/api.zip にまとめる（Lambda provided.al2023 用）
make clean                     # build/ を削除
go test ./...                  # 全テスト
go test ./internal/domain -run TestForecastDate   # 単一テストを実行
golangci-lint run ./...        # 静的解析（設定は .golangci.yml）
terraform -chdir=terraform/envs/dev fmt -check && terraform -chdir=terraform/envs/dev validate && terraform -chdir=terraform/envs/dev plan
```

### ローカルでの動作確認

`make run` の前に `docker compose up -d` で DynamoDB Local を起動しておく。`cmd/local` は本物の Open-Meteo と DynamoDB Local を使い、ログは JSON で標準出力に出す。

```sh
docker compose up -d
make run
curl -i 'http://localhost:8080/weather?location=tokyo'      # 200。1回目は "forecast fetched from weather API"、2回目は "forecast found in cache" がログに出る
curl -i 'http://localhost:8080/weather?location=atlantis'   # 400
```

- 設定は環境変数 `DYNAMODB_ENDPOINT` と `DYNAMODB_TABLE_NAME`（どちらも必須。`make run` が `http://dynamodb-local:8000` と `weather-notify` を渡す）。待ち受けのポートは `api/openapi.yaml` の `servers` に合わせて 8080 で固定。
- DynamoDB Local は `-inMemory` で動かしていて再起動するとデータとテーブルが消えるため、`cmd/local` は起動のたびに `weather-notify` テーブルがなければ作る（あればそのまま使う）。キャッシュを消したいときは `docker compose restart dynamodb-local` する。
- DynamoDB Local はクレデンシャルを検証しないので、`cmd/local` はダミーのクレデンシャルで接続する（ホストの SSO の認証情報をコンテナに持ち込まない）。

### デプロイ（dev 環境）

`plan` / `apply` は `build/api.zip` のハッシュを読むので、先に `make build` を実行する。AWS への認証は `aws sso login` で行う（`default` プロファイルを使うので `AWS_PROFILE` の指定は不要）。

```sh
make build
terraform -chdir=terraform/envs/dev plan
terraform -chdir=terraform/envs/dev apply
terraform -chdir=terraform/envs/dev output weather_url     # API の URL を表示
curl -i '<weather_url>?location=tokyo'                      # 200 が返ることを確認（アダプタを組み立てるまでは 500）
aws logs tail /aws/lambda/tempestas-dev-api --since 30m    # Lambda のログを確認
```

DynamoDB の結合テストは testcontainers（DynamoDB Local）を使うため、Docker が起動している必要がある。テストは開発用コンテナの中で実行するので、testcontainers がコンテナの中からホストの Docker を使えるように、`docker-compose.yml` の `app` サービスに次を設定している。

- `/var/run/docker.sock` のマウント: コンテナの中からホストの Docker デーモンに接続し、DynamoDB Local のコンテナを起動するため。
- `TESTCONTAINERS_HOST_OVERRIDE=host.docker.internal`: 起動した DynamoDB Local のポートはホストに公開されるので、開発用コンテナからはホスト経由で接続する必要があるため（既定のままだとコンテナ自身の localhost に接続してしまう）。
- `extra_hosts: host.docker.internal:host-gateway`: Docker Desktop では `host.docker.internal` が最初から引けるが、Linux（GitHub Actions のランナーなど）では引けないため。

結合テスト（`internal/adapter/dynamostore` と `cmd/local`）と `docker-compose.yml` の `dynamodb-local` サービスは、同じバージョンの DynamoDB Local のイメージを使う（バージョンを上げるときはすべてそろえる）。

### ツールのバージョン

- **Go 1.27.3:** ローカルの Go は gopls などエディタ用にだけ使い、ビルド・テスト・lint は Docker のコンテナ（Go 1.27.3）の中で行う。上記の `go` / `golangci-lint` のコマンドは、コンテナの中で実行する想定。`make` はホストで実行し、ビルドなどは Makefile の中からコンテナを呼び出す。開発用コンテナは `docker-compose.yml` の `app` サービス（profile `tools` のため `docker compose up` では起動しない）で、`docker compose run --rm app go build ./...` のように使う。イメージは `docker/app/Dockerfile`（`golang:1.27.3` に `zip` と golangci-lint を追加したもの）。ソースコードはバインドマウントでホストと共有しているので、編集はホストで行う。
- **golangci-lint v2.15.0:** 開発用コンテナに `go install` で入れ、コンテナの Go 1.27.3 でビルドする。golangci-lint は自身をビルドした Go の `go/types` などで解析するため、ビルドした Go が `go.mod` の Go より古いと解析できない（ビルド済みのバイナリやホストに入れたものではバージョンがずれることがある）。Go 1.27 に対応したのは v2.13.0 から。Go を上げるときは、新しい Go に対応した版に上げる。
- **Terraform 1.17.1:** ローカルにインストールしたものを使う。
- **make:** ホストに必要（macOS と GitHub Actions の Ubuntu ランナーには最初から入っている）。

## アーキテクチャ

クリーンアーキテクチャ風のレイヤー構成。依存の向きは「アダプタ → ユースケース → ドメイン」で、内側のレイヤーは外側を知らない。

- **ドメイン** — 値オブジェクトとエンティティ。入力のバリデーションはここに置く。
  - 値1つの制約は値オブジェクト、値どうしの関係はエンティティで守る。
  - ドメインモデルはファクトリ関数でだけ生成する。フィールドは非公開にし、ゼロ値を直接使う前提のコードやテストは書かない。
  - エラーはセンチネルエラーで返し、外側のレイヤーが `errors.Is` で判別する。利用者の入力を検証するエラーと、外部APIから受け取った値を検証するエラーは区別できるようにする。
  - 現在時刻は引数で受け取り、ドメインの中で取得しない。タイムゾーンは tzdata に依存しない固定オフセットで表す。
  - 外部APIの表現（コード値など）からドメインの値への変換は外部APIの都合なので、ドメインではなくアダプタで行う。
  - 外部からの入力は座標などの生の値ではなく、ドメインで定めた識別子（地域コードなど）で受け付け、値オブジェクトに閉じ込める。
- **ユースケース** — アプリケーションの処理の流れ。外部APIとキャッシュはポート（インターフェース）として、使う側であるユースケースに定義し、アダプタが実装する。
  - 外部APIの呼び出しには料金がかかるため、呼び出し回数を抑えることを要件とし、キャッシュを使うかの判断はユースケースで行う。キャッシュにあれば外部APIを呼ばずに返し、なければ外部APIから取得してキャッシュに保存してから返す。
  - キャッシュの読み込みに失敗したときは、外部APIの呼び出しが増えるのを避けるため、外部APIは呼ばずにエラーを返す。
  - キャッシュへの保存に失敗したときは、予報は取得できているのでエラーにせず、エラーレベルのログを出して予報を返す。
  - キャッシュの保存先やその技術（期限の設定方法など）はアダプタの都合なので、ユースケースは知らない。
  - APIの入口からも次のフェーズのバッチ（定期実行）からも同じユースケースを呼ぶため、HTTP や Lambda などの入口に依存する処理を入れない。通知のためのイベントの発行もユースケースには入れない（理由は「通知フロー（次のフェーズ）」）。
  - ユニットテストではポートを mock に差し替える（TDDで進める）。
- **アダプタ** — 入口（HTTP ハンドラ）と、ポートの実装（外部APIのクライアント、キャッシュ）。
  - HTTP ハンドラは標準ライブラリで書き、HTTPフレームワークは使わない。ユースケースは、ハンドラ側に定義した非公開のインターフェース越しに呼ぶ。
  - エラーと HTTP ステータスの対応は、利用者の入力のバリデーションエラーを 400、外部APIの失敗（必要な値が欠けている場合や、受け取った値がドメインの検証を通らない場合を含む）を 502、キャッシュの読み書きの失敗などそれ以外を 500 とする。
  - 外部APIのクライアントには必ずタイムアウトを設定し、テストではスタブのHTTPサーバーを使う。
- **エントリポイント** — Lambda とローカル用のサーバーは同じ HTTP ハンドラを使う。Lambda のイベントの変換はエントリポイントに閉じ込め、Lambda 専用のロジックをハンドラに入れない。
- **API仕様** — OpenAPI の定義を正とし、仕様を先に決めてから実装する。エンドポイントやレスポンスを変えるときは、OpenAPI を先に更新する。

### DynamoDB

- テーブルは1つだけ。次のフェーズで購読情報も同じテーブルに入れる**シングルテーブル設計**を前提にしている。
- テーブル名は環境変数 `DYNAMODB_TABLE_NAME` で渡し、コードには書かない。AWS 上では、ほかのリソースと接頭辞をそろえて `tempestas-dev-weather-notify` にしている（Terraform が Lambda の環境変数に設定する）。ローカルの DynamoDB Local では `weather-notify`。
- AWS 上のテーブルには PITR も削除保護も設定しない。今のテーブルには予報のキャッシュしか入っておらず、消えても外部 API から取り直せるため。購読情報は消えると取り直せないので、同じテーブルに入れるときに見直す。
- キーは `PK = LOC#<location>`、`SK = DATE#<YYYY-MM-DD>`。MVPのアクセスパターンは `GetItem` 1種類だけ。
- `expiresAt`（UNIX秒）は TTL 属性で、取得からおよそ3時間後に設定する。TTL は期限が来てもすぐにはアイテムを消さない（数日遅れることもある）ため、読み込むときにも `expiresAt` を現在時刻と比べ、期限切れならキャッシュにないものとして扱う。
- 予報のアイテムの属性は次のとおり。PK には地域コードを自然キーとして使うので、**地域コードは一度公開したら変えない**。

  | 属性 | 型 | 例 | 補足 |
  |---|---|---|---|
  | `PK` | S | `LOC#tokyo` | |
  | `SK` | S | `DATE#2026-11-23` | |
  | `location` | S | `tokyo` | キーを分解しなくて済むよう、別の属性にも持つ |
  | `date` | S | `2026-11-23` | 同上 |
  | `weather` | S | `clear` | WMO のコードではなく、ドメインの値で保存する（外部 API を変えてもキャッシュの形が変わらないように） |
  | `maxTemperature` / `minTemperature` | N | `18.2` | 中身で検索しないので、入れ子の Map にせず平らに持つ |
  | `precipitationProbability` | N | `10` | |
  | `expiresAt` | N | `1795400000` | TTL 属性（UNIX 秒） |

- 読み込んだアイテムは、地域と日付はキーに使った引数の値を使い、それ以外の値はドメインのファクトリ関数で生成する。値がドメインの検証を通らない場合は `dynamostore.ErrInvalidItem` を返し、ドメインのエラーは `errors.Is` で判別できないようにする（外部 API から受け取った値の検証エラー（502）と取り違えないようにするため。ハンドラでは 500 になる）。
- アダプタ `internal/adapter/dynamostore` は AWS SDK で直接 `GetItem` / `PutItem` を呼び、汎用のデータアクセス層や ORM は挟まない（ユースケースとの境界はポートで切れていて、アクセスパターンも `GetItem` 1種類だけのため）。次のフェーズで購読情報を足すときも、このパッケージに実装を足す。
- 次のフェーズでは、通知Lambdaが地域から購読者を引くアクセスパターンと、通知済みを記録する冪等キー（購読ID + 日付）が加わる。購読情報のキー設計は購読APIを設計するときに決める。

### 通知フロー（次のフェーズ）

完成形は**イベント駆動**で、その日の予報が用意できたタイミングで購読者に通知する。構成図は `docs/full-architecture.drawio`（README には書き出した `docs/full-architecture.svg` を載せる）。

1. EventBridge Scheduler が毎朝、取得Lambdaを起動する。
2. 取得Lambdaは対応しているすべての地域について、その日の予報を地域ごとに1回だけ `GetDailyForecast` で用意し、地域ごとに `ForecastReady`（`location`、`date` と予報の中身）を EventBridge のカスタムバスに発行する。
3. EventBridge のルールがイベントを SQS（DLQ 付き）に送る。
4. 通知Lambdaはイベントの地域の購読者を DynamoDB から `Query` し、購読者1人ずつ SES（`SendEmail`）でメールを送る。

- 取得Lambdaは購読者も通知先も知らない。誰にどう通知するかはイベントを受け取る側が決める。受け取る処理を増やすときはルールを足し、取得Lambdaは変えない。
- 取得Lambdaは購読情報を読まない。購読されている地域だけに絞らず、固定リストのすべての地域のイベントを発行する。購読者がいない地域は通知Lambdaが何もせずに終える。
- イベントに予報の中身を入れるので、通知Lambdaは予報のキャッシュを読まない（TTL で消えたあとに再処理されても困らないようにするため）。
- `ForecastReady` の意味は「その日の予報が用意できた」であり、「外部APIから取得した」ではない。`GetDailyForecast` はキャッシュを先に見るので、事前に `GET /weather` が呼ばれていると外部APIへの取得が起きない。そのためイベントはユースケースの中ではなく、取得Lambdaが予報を手に入れたあとに、キャッシュから取ったかどうかに関係なく発行する。
- 通知Lambdaは1つのイベントで地域の購読者全員に送るので、再配信（EventBridge と SQS は少なくとも1回の配信）に備えて購読ID + 日付の冪等キーで二重送信を防ぐ。購読者ごとに「冪等キーがあればスキップ → SES で送信 → 冪等キーを記録（TTL 付き）」の順で処理する。記録を送信のあとにするのは、送信に失敗した購読者に届かなくなるのを避けるため（二重に届くのは送信と記録の間で止まったときだけ）。
- 宛先は1通に全員を入れず、購読者1人ずつ送る（アドレスを互いに見せないためと、冪等キーを購読者ごとに記録するため）。
- Slack への通知は行わない。

### インフラ / CI

- リージョンは東京（`ap-northeast-1`）。ローカルから AWS への認証は IAM Identity Center（SSO）のプロファイルを使い、IAM ユーザーのアクセスキーは使わない。
- ほかのリソースと区別するため、Terraform で作るリソースにはすべて `Project = tempestas` のタグを付ける（provider の `default_tags` で設定する）。
- Lambda は `provided.al2023` / arm64、API Gateway は HTTP API（REST APIではない）、DynamoDB はオンデマンド課金。
- Terraform の state は S3 backend に置き、`use_lockfile` でロックする（DynamoDBのロックテーブルは使わない）。`terraform/bootstrap` で state 用のバケットを作り、`terraform/envs/dev` で環境を構築する。モジュールへの分割は通知フローを追加するときまで行わない。
- GitHub Actions から AWS への認証は OIDC で行い、長期のアクセスキーは使わない。PRでは lint・テスト・`terraform fmt -check`/`validate`/`plan` を実行し、main へのマージ時にビルドと `apply` を実行する。
- IAM ポリシーは最小権限で書く。

### ログ

`log/slog` を使い、JSON形式で出力する（CloudWatch Logs Insights で検索できるようにするため）。Lambda の `log_format` も `JSON` にしているので、Lambda が出す `platform.start` / `platform.report` などのログも JSON になり、アプリのログと同じ形式で検索できる。

## 実装規約

- テストで差し替える実装は、コメント・ドキュメント・コミットメッセージ・PR で「mock」と書き、「偽物」とは書かない。

## コードコメント方針

### 原則
コメントは「コードを読んでも復元できない情報」のみ記載する。
具体的には「現在進行形のWHY（なぜこの実装を選んだか）」のみをコード内に残す。
コード内コメントには「現在進行形のWHY」のみを書く。
変更履歴はGitに、チケット参照はIssueに、設計背景はこのファイルに書く。

### 情報の置き場所（これを必ず守ること）
- 変更履歴・実装経緯 → Gitコミットメッセージ
- チケット・タスク参照 → Issue番号のみ（例: `# see: #892`）
- 仕様・設計背景 → このCLAUDE.mdまたは設計ドキュメント
- 現在進行形のWHY → コード内コメント（唯一ここに書くもの）

### 禁止する具体的なパターン（NG例）
以下の形式のコメントは書かない:

- ❌ 型・引数の説明（シグネチャで分かる）

  ```
  # price: 商品価格（float）
  # rate: 割引率（float, 0〜1）
  ```

- ❌ 処理の言い換え（コードを読めば分かる）

  ```
  # リストをループしてフィルタリングする
  ```

- ❌ 使用例（doctestまたはテストコードに書く）

  ```
  # 例: calculate_discount(1000, 0.2) → 800.0
  ```

- ❌ 変更履歴・担当者（Gitログに書く）

  ```
  # 2024-03-01 〇〇対応のため修正
  ```

- ❌ 関数・型の doc コメントで、名前とシグネチャを言い換えただけの1行目（Go の慣習の「<名前> は〜」で始める形でも書かない）

  ```go
  // newDynamoDBClient は endpoint の DynamoDB Local に接続するクライアントを返す。
  ```

- ❌ テスト関数・テストヘルパーで、テスト名やアサーションを言い換えただけのコメント

  ```go
  // 必須の環境変数が未設定または空のときは、どの変数が足りないかをエラーで示す。
  ```

- ❌ このファイルにすでに書いた手順や前提の繰り返し（Makefile のコメントなども含む）

  ```make
  # 先に docker compose up -d で dynamodb-local を起動しておく。
  ```

### 説明と WHY が混ざったコメント
1つのコメントに処理の説明と WHY が混ざっているときは、説明の部分だけを消して WHY を残す。WHY だけになった doc コメントは、名前で始まらなくてよい。

```go
// ❌ 1行目は説明、2行目以降が WHY
// ensureTable は tableName のテーブルがなければ作り、あればそのまま使う。
// DynamoDB Local は -inMemory で動かしていて再起動するとテーブルが消えるため、起動のたびに呼ぶ。

// ✅ WHY だけを残す
// DynamoDB Local は -inMemory で動かしていて再起動するとテーブルが消えるため、起動のたびに呼ぶ。
```

### 読点（`、`）の打ち方
読点は、打たないと区切りを読み違えるところにだけ打つ。「〜は、」「〜と、」のように助詞のたびに打たない。1文に読点が3つ以上要るときは、文を分ける。

```go
// ❌ 助詞のたびに読点を打っている
// logger には、予報をキャッシュから返したか外部 API から取得したか（外部 API の呼び出し回数を追えるようにするため）と、
// キャッシュへの保存の失敗を出力する。

// ✅ 区切りが必要なところだけに打つ
// 外部 API の呼び出し回数を追えるようにするため、予報をキャッシュから返したか外部 API から取得したかを logger に出力する。
```

### 残すコメントの例
- 値や設定を選んだ理由（例: 待ち受けのポートを `api/openapi.yaml` の `servers` に合わせる、ダミーのクレデンシャルを使う理由）
- コードからは読み取れない制約（例: 呼び出し側との約束として、引数に nil を渡せないこと、イメージのバージョンをほかのファイルとそろえること）
- テストで、そのケースを確かめる理由や、入力が失敗する理由がコードから分からないもの（例: テーブル名 `"ab"` は3文字未満なので作成に失敗する）
- Issue などで書くことが求められているパッケージコメント（目的を書き、処理の説明にしない）
