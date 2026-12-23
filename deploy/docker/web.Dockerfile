# The built React UI served by nginx, which also proxies /api to the API.
# Build context: the repository root (see compose.yaml).
FROM node:26-alpine AS build
WORKDIR /src
COPY apps/web/package.json apps/web/package-lock.json ./
RUN npm ci --no-fund --no-audit
COPY apps/web ./
RUN npm run build && rm -f dist/assets/*.map

FROM nginxinc/nginx-unprivileged:stable-alpine
COPY deploy/docker/nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /src/dist /usr/share/nginx/html
EXPOSE 8080
