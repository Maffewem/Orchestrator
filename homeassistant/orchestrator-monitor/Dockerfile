ARG BUILD_FROM
FROM ${BUILD_FROM}
RUN apk add --no-cache curl ca-certificates jq
COPY run.sh /run.sh
RUN chmod +x /run.sh
CMD ["/run.sh"]
