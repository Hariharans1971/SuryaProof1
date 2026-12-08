FROM golang:1.25-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -buildvcs=false -trimpath -o /out/suryaproof .

FROM debian:bookworm-slim
COPY --from=build /out/suryaproof /usr/local/bin/suryaproof
USER 65532:65532
ENTRYPOINT ["suryaproof"]
