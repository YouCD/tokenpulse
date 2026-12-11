# syntax=docker/dockerfile:1
## Token Pulse 多阶段构建：前端(Vite) → 后端(embed_web 嵌入前端) → alpine 运行

# ---------- 前端构建 ----------
FROM node:22-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# ---------- 后端构建 ----------
FROM golang:1.27.1-alpine AS builder
ENV GOPROXY=https://goproxy.cn,direct
WORKDIR /src

# 先复制依赖文件，利用 Docker 层缓存
COPY go.mod go.sum ./
RUN go mod download

COPY . .
# 嵌入前端产物（embed_web build tag 要求 web/dist 存在）
COPY --from=web /web/dist ./web/dist

RUN CGO_ENABLED=0 GOOS=linux \
    go build -trimpath -tags embed_web \
    -ldflags="-w -s" \
    -o /app/token-pulse .

# ---------- 最终运行 ----------
FROM alpine:latest

LABEL maintainer="youcd"
LABEL description="token-pulse - LLM token usage dashboard"

ENV TZ=Asia/Shanghai
RUN ln -snf /usr/share/zoneinfo/$TZ /etc/localtime && echo $TZ > /etc/timezone

COPY --from=builder /app/token-pulse /app/token-pulse

WORKDIR /app
EXPOSE 8081

ENTRYPOINT ["/app/token-pulse"]