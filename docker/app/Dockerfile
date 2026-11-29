FROM golang:1.27.3

RUN apt-get update \
    && apt-get install -y --no-install-recommends zip \
    && rm -rf /var/lib/apt/lists/*

# golangci-lint は解析に、自身をビルドした Go の go/types などを使う。
# ビルド済みのバイナリだと、それをビルドした Go がこのコンテナの Go より古いときに解析できないため、
# go install でこのコンテナの Go からビルドして、バージョンを必ずそろえる。
# Go 1.27 に対応したのは v2.13.0 から。
ARG GOLANGCI_LINT_VERSION=v2.15.0
RUN GOTOOLCHAIN=local go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@${GOLANGCI_LINT_VERSION} \
    && rm -rf /root/.cache/go-build /go/pkg/mod
