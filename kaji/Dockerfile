FROM golang:1.27 AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=${VERSION}" -o /kaji ./cmd/kaji

FROM gcr.io/distroless/static-debian12
COPY --from=build /kaji /usr/local/bin/kaji
ENTRYPOINT ["kaji"]
CMD ["node"]
