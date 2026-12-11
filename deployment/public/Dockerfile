FROM node:24-alpine
WORKDIR /app
COPY package*.json ./
RUN npm ci --omit=dev --ignore-scripts --no-audit --no-fund
COPY resource.mjs ./
USER node
CMD ["node", "resource.mjs"]
