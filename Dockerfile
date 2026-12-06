FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod *.go ./
RUN go test ./...
RUN CGO_ENABLED=0 go build -trimpath -o /collector .

FROM alpine:3.22
RUN mkdir -m 0700 /data && chown 65532:65532 /data
COPY --from=build /collector /usr/local/bin/collector
USER 65532:65532
ENTRYPOINT ["collector"]
