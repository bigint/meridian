# The app script/lab-nodes-e2e.sh deploys through kaji node: busybox httpd on
# port 3000. GET / answers "<VERSION> <HELLO_SECRET>", written when the
# container starts, so a rotated secret shows once the container is replaced.
# GET /up answers 200 for Torii's health check.
FROM busybox:latest
ARG VERSION=v1
ENV VERSION=$VERSION
RUN mkdir -p /www && echo ok > /www/up
EXPOSE 3000
CMD ["sh", "-c", "echo \"$VERSION $HELLO_SECRET\" > /www/index.html && exec httpd -f -p 3000 -h /www"]
