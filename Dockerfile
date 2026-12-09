# Stage 1: Build the Go Backend
FROM golang:1.26-alpine AS backend-builder

WORKDIR /app
COPY . .

# Add build arguments for debug mode and versioning
ARG DEBUG=false
ARG GIN_MODE=release
ENV GIN_MODE=${GIN_MODE}
ARG VERSION
ENV VERSION=${VERSION}

# Set build tags based on the DEBUG flag and include versioning information
RUN if [ "$DEBUG" = "true" ]; then \
      go mod download && go build -o server -tags debug -ldflags="-X main.version=DEBUG" ./cmd/server/main.go; \
    else \
      go mod download && go build -o server -ldflags="-X main.version=${VERSION}" ./cmd/server/main.go; \
    fi

# Stage 2: Build the Vue.js Frontend
FROM node:23-alpine AS frontend-builder

WORKDIR /app
COPY ui/package.json ui/package-lock.json ./
RUN npm install --legacy-peer-deps

# Add build arguments for customization
ARG VITE_API_URL="/api"
ARG VITE_APP_TITLE="GopherDrop"
ARG VITE_APP_DESCRIPTION="Secure one-time secret and file sharing"

ENV VITE_API_URL=${VITE_API_URL}
ENV VITE_APP_TITLE=${VITE_APP_TITLE}
ENV VITE_APP_DESCRIPTION=${VITE_APP_DESCRIPTION}

COPY ui ./
RUN npm run build

# Stage 3: Combine Backend and Frontend into a Single Image
FROM nginx:1.30.7-alpine@sha256:bef154735288bc38d99fac41ae63730684bcc661503673a04a0f9bc526ba8598

# Add OCI Image Spec labels
ARG GIT_COMMIT_SHA
ARG GIT_VERSION

LABEL org.opencontainers.image.title="GopherDrop" \
      org.opencontainers.image.description="GopherDrop - Secure one-time secret sharing service" \
      org.opencontainers.image.source="https://github.com/kek-Sec/gopherdrop" \
      org.opencontainers.image.url="https://github.com/kek-Sec/gopherdrop" \
      org.opencontainers.image.documentation="https://github.com/kek-Sec/gopherdrop" \
      org.opencontainers.image.licenses="MIT"

# Copy the Go server binary
COPY --from=backend-builder /app/server /app/server

# Copy the frontend static files
COPY --from=frontend-builder /app/dist /usr/share/nginx/html

# Copy Nginx configuration
COPY nginx.conf /etc/nginx/conf.d/default.conf

# Create the storage directory for the backend
RUN mkdir -p /app/storage

# Expose the ports for Nginx and the Go server
EXPOSE 80 8080

# Run nginx as PID 1 and the Go server beside it; the container stops when either exits
COPY --chmod=755 entrypoint.sh /app/entrypoint.sh

# Healthy only when nginx can reach the API server
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1/api/limits || exit 1

CMD ["/app/entrypoint.sh"]
