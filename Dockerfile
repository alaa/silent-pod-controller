FROM golang:1.25-alpine AS builder

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /silent-pod-controller .

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=builder /silent-pod-controller /silent-pod-controller

USER nonroot:nonroot
EXPOSE 9090

ENTRYPOINT ["/silent-pod-controller"]