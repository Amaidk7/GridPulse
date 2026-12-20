# syntax=docker/dockerfile:1
FROM node:25-alpine AS build
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci
COPY . .
RUN npm run build

# slim: nginx ke xslt/image-filter modules ke bina, matlab kam OS packages aur kam CVEs.
# apk upgrade: base image banne ke baad aaye security fixes bhi.
FROM nginxinc/nginx-unprivileged:stable-alpine-slim
USER root
RUN apk add --no-cache --upgrade nginx \
 && apk upgrade --no-cache --available
USER 101
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/dist /usr/share/nginx/html
EXPOSE 8080