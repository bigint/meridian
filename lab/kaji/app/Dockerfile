# A tiny web app for the Kaji smoke: busybox httpd on port 3000. GET / names
# the version (BODY); GET /up answers 200, or 404 when HEALTHY=no, so Torii's
# health check fails.
FROM busybox:latest
ARG BODY=A
ARG HEALTHY=yes
RUN mkdir -p /www && echo "$BODY" > /www/index.html && \
    if [ "$HEALTHY" = yes ]; then echo ok > /www/up; fi
EXPOSE 3000
CMD ["httpd", "-f", "-p", "3000", "-h", "/www"]
