# syntax=docker/dockerfile:1
# Terrafy with OpenTofu, TFLint and Trivy, for CI and containers.
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/SomnaiseResearch/terrafy/internal/buildinfo.Version=${VERSION}" -o /out/terrafy ./cmd/terrafy

FROM ghcr.io/opentofu/opentofu:minimal AS tofu
FROM ghcr.io/terraform-linters/tflint:latest AS tflint
FROM aquasec/trivy:latest AS trivy

FROM alpine:3
RUN apk add --no-cache git ca-certificates bash openssh-client \
 && adduser -D -h /home/terrafy terrafy
COPY --from=tofu /usr/local/bin/tofu /usr/local/bin/tofu
COPY --from=tflint /usr/local/bin/tflint /usr/local/bin/tflint
COPY --from=trivy /usr/local/bin/trivy /usr/local/bin/trivy
COPY --from=build /out/terrafy /usr/local/bin/terrafy
USER terrafy
WORKDIR /work
ENV TERRAFY_TERRAFORM_BINARY=tofu
ENTRYPOINT ["terrafy"]
CMD ["--help"]
