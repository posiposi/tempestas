FROM golang:1.27.3

RUN apt-get update \
    && apt-get install -y --no-install-recommends zip \
    && rm -rf /var/lib/apt/lists/*

ARG GOLANGCI_LINT_VERSION=v2.15.0
RUN GOTOOLCHAIN=local go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@${GOLANGCI_LINT_VERSION} \
    && rm -rf /root/.cache/go-build /go/pkg/mod
