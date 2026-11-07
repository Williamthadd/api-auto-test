# Build context: testbed/ (see deploy/docker-compose.yml).
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/testbed .

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/testbed /testbed
EXPOSE 8090
USER nonroot:nonroot
ENTRYPOINT ["/testbed", "-addr", ":8090"]
