# syntax=docker/dockerfile:1
# webMine 生产镜像：前端 vite build → Go 静态编译（单二进制直供 web/dist）→ 最小运行镜像
# 构建上下文必须是仓库根目录（compose 里 context: ..）

# ---- 1) 前端构建 ----
FROM node:22-alpine AS web-build
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# ---- 2) Go 构建（运营 CLI + API 两个二进制一起出）----
FROM golang:1.26-bookworm AS go-build
WORKDIR /src
ENV CGO_ENABLED=0 GOOS=linux
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -trimpath -ldflags="-s -w" -o /out/webmine-api ./cmd/webmine-api \
 && go build -trimpath -ldflags="-s -w" -o /out/webmine-cli ./cmd/webmine-cli

# ---- 3) 运行镜像 ----
# 选 debian-slim 而不是 scratch/distroless：要 tzdata、ca-certificates，健康检查还要 curl
FROM debian:bookworm-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates tzdata curl \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --system --uid 10001 --create-home app

WORKDIR /app
COPY --from=go-build /out/webmine-api /out/webmine-cli /usr/local/bin/
COPY --from=web-build /src/web/dist /app/web/dist
COPY --chown=app:app migrations /app/migrations
RUN mkdir -p /app/config /data /logs /backup && chown -R app:app /data /logs /backup

USER app
ENV TZ=Asia/Shanghai
EXPOSE 8080
HEALTHCHECK --interval=15s --timeout=3s --start-period=10s --retries=3 \
  CMD curl -fsS http://127.0.0.1:8080/healthz || exit 1
CMD ["webmine-api"]
