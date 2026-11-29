# hlas. — static Go binary in a minimal non-root image (~15 MB).
FROM golang:1.26.11-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN mkdir /data-empty && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /hlas ./cmd/hlas

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /hlas /hlas
# distroless has no shell; create the data dir owned by the nonroot user (65532)
COPY --from=build --chown=65532:65532 /data-empty /data
ENV HLAS_ADDR=:8080 HLAS_DB=/data/hlas.db
VOLUME /data
EXPOSE 8080
USER nonroot
ENTRYPOINT ["/hlas"]
