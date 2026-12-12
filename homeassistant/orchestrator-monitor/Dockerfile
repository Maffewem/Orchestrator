# Supervisor no longer passes BUILD_FROM, so the base image has a default. Plain Alpine is enough:
# run.sh needs only curl and jq, and does not use the Home Assistant base image's s6 or bashio.
ARG BUILD_FROM=alpine:3.22
FROM ${BUILD_FROM}
RUN apk add --no-cache curl ca-certificates jq
COPY run.sh /run.sh
RUN chmod +x /run.sh
CMD ["/run.sh"]
