FROM golang:1.26-alpine AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /termulaa-relay .

FROM alpine:3
RUN apk add --no-cache ca-certificates && adduser -D -u 1000 termulaa-relay && install -d -o termulaa-relay /data
COPY --from=build /termulaa-relay /usr/local/bin/termulaa-relay
USER termulaa-relay
ENV TERMULAA_RELAY_DATA=/data
VOLUME /data
EXPOSE 8585
ENTRYPOINT ["termulaa-relay"]
CMD ["serve", "--addr", "0.0.0.0:8585"]
