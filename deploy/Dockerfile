# One image for the coordinator and the workers, so that every test binary is at
# the same path, with the same hash, on both sides. Build it from the root of the
# repository:
#
#	docker build -f deploy/Dockerfile -t flakefleet:dev .

FROM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.26-alpine AS build
WORKDIR /src
# Static binaries, and no C compiler is needed.
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY proto/ proto/
COPY corpus/testdata/ corpus/testdata/
RUN go build -trimpath -o /out/bin/ ./cmd/coordinator ./cmd/worker
# The built-in suites. Nothing else can be run.
RUN for suite in shop library booking courier ledger; do \
		go test -c -trimpath -o /out/suites/$suite.test ./corpus/testdata/$suite || exit 1; \
	done \
	&& go test -c -trimpath -o /out/suites/sleep.test ./cmd/ff/testdata/scaling/sleep \
	&& go test -c -trimpath -o /out/suites/smoke.test ./cmd/ff/testdata/smoke

FROM alpine:3.23
RUN addgroup -g 10001 flakefleet && adduser -D -H -u 10001 -G flakefleet flakefleet
COPY --from=build /out/bin/ /app/bin/
COPY --from=build /out/suites/ /app/suites/
COPY --from=web /src/web/dist/ /app/web/
USER 10001:10001
# Tests run in the worker's directory, so it must be one they can write to.
WORKDIR /tmp
