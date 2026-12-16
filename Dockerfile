# 使用官方 Node 镜像构建管理前端
FROM node:22-alpine AS webbuild

WORKDIR /web
COPY web/package*.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# 使用官方 Golang 镜像作为构建环境
FROM golang:1.24-alpine AS build

# 设置工作目录
WORKDIR /app

# 先复制 go.mod 和 go.sum 文件以便更好地利用缓存
COPY go.mod go.sum* ./

# 下载依赖
RUN go mod download

# 复制源代码
COPY . .

# 将前端构建产物放入嵌入目录，使用 embedweb 标签把前端打进二进制
COPY --from=webbuild /web/dist ./internal/frontend/dist
RUN CGO_ENABLED=0 GOOS=linux go build -tags embedweb -o main ./cmd/proxyflow

# 创建最小化的生产镜像
FROM alpine:latest

RUN apk add --no-cache ca-certificates

# 创建应用目录并设置权限
WORKDIR /app
COPY --from=build /app/main .

# Persist the complete database directory. Run ./main init before the first start.
RUN mkdir -p /app/data && chmod 700 /app/data
ENV PROXY_DB=/app/data/proxyflow.db
VOLUME ["/app/data"]

# 运行可执行文件
CMD ["./main"]
