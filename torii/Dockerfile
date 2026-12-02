FROM golang:1.27 AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=${VERSION}" -o /torii ./cmd/torii

FROM gcr.io/distroless/static-debian12
COPY --from=build /torii /usr/local/bin/torii
ENTRYPOINT ["torii"]
CMD ["run"]
