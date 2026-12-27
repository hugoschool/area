FROM golang:1.26.10@sha256:cfa27959837144bf4649802ba38e59daffd0dd2a7994aa83daaf113285b0f551 AS builder
WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY ./ ./
ARG COMMIT_SHA=unknown
RUN go build -ldflags "-X github.com/hugoschool/area/backend/buildinfo.Commit=${COMMIT_SHA}" -o backend \
    && go build -o promote-admin ./cmd/promote-admin

FROM golang:1.26.10@sha256:cfa27959837144bf4649802ba38e59daffd0dd2a7994aa83daaf113285b0f551 AS runner
WORKDIR /app

COPY --from=builder /app/backend /app/backend
COPY --from=builder /app/promote-admin /app/promote-admin

CMD ["./backend"]
