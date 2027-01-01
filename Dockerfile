FROM node:22-alpine
WORKDIR /app
COPY server.js package.json ./
COPY public ./public
ENV PORT=7878 DATA_DIR=/data
VOLUME /data
EXPOSE 7878
CMD ["node","server.js"]
