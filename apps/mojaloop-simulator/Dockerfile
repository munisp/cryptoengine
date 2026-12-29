FROM golang:1.26-alpine AS build
WORKDIR /src
COPY apps/mojaloop-simulator/main.go ./
RUN CGO_ENABLED=0 go build -trimpath -o /out/mojaloop-simulator main.go

FROM alpine:3.22
RUN adduser -S -D -u 10003 anytime
COPY --from=build /out/mojaloop-simulator /usr/local/bin/mojaloop-simulator
USER 10003:10003
EXPOSE 4200
ENTRYPOINT ["/usr/local/bin/mojaloop-simulator"]
