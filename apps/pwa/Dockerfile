FROM node:22-bookworm AS build
RUN apt-get update && apt-get install -y --no-install-recommends python3 && rm -rf /var/lib/apt/lists/*
WORKDIR /workspace
COPY package.json package-lock.json tsconfig.base.json ./
COPY packages/contracts/package.json packages/contracts/
COPY packages/wallet/package.json packages/wallet/
COPY apps/pwa/package.json apps/pwa/
RUN npm ci
COPY packages/contracts packages/contracts
COPY packages/wallet packages/wallet
COPY apps/pwa apps/pwa
COPY scripts/generate_icons.py scripts/generate_icons.py
ARG VITE_API_URL=http://localhost:4000
ENV VITE_API_URL=${VITE_API_URL}
RUN npm run build -w @anytime/contracts && npm run build -w @anytime/wallet && npm run build -w @anytime/pwa

FROM nginxinc/nginx-unprivileged:1.27-alpine
COPY deploy/nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /workspace/apps/pwa/dist /usr/share/nginx/html
EXPOSE 8080
