FROM --platform=$BUILDPLATFORM golang:1.26.12-alpine3.24@sha256:331a6c8bb44067c328e5bf9b1dece056b1583432ece8f14fd160166c12fc98ef AS build

ENV GOTOOLCHAIN=local
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build \
    -trimpath -buildvcs=false -ldflags="-s -w" -o /out/ \
    ./cmd/xp-control ./cmd/xp-events ./cmd/xp-analytics \
    ./cmd/xp-storage ./cmd/xp-datasets ./cmd/xp-statistics \
    ./cmd/xp-offline ./cmd/xp-offline-thinkpixel ./cmd/xp-shadow

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5

LABEL org.opencontainers.image.title="ThinkPixelXP" \
      org.opencontainers.image.source="https://github.com/bdobrica/ThinkPixelXP"
COPY --from=build /out/ /usr/local/bin/
USER 65532:65532
CMD ["/usr/local/bin/xp-control"]
