# Build stage
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine AS builder

ARG TARGETPLATFORM
ARG BUILDPLATFORM
ARG TARGETOS=linux
ARG TARGETARCH

WORKDIR /app

# Copy go mod files
COPY go.mod go.sum ./
RUN go mod download

# Copy source code
COPY . .

# Build the application for target platform
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -ldflags="-w -s" -o webshell main.go

# Final stage
FROM --platform=$TARGETPLATFORM alpine:latest

# Install Bash for interactive terminal sessions and CA certificates for HTTPS.
RUN apk upgrade --no-cache && apk add --no-cache bash ca-certificates tzdata

WORKDIR /root/

# Copy binary from builder
COPY --from=builder /app/webshell .

EXPOSE 8080

CMD ["./webshell"]
