# A pretend VM for the installer e2e: systemd as PID 1, nothing else of
# Meridian's. BASE is debian:12 or ubuntu:24.04.
ARG BASE=debian:12
FROM ${BASE}
ENV container=docker DEBIAN_FRONTEND=noninteractive
RUN apt-get update && \
    apt-get install -y --no-install-recommends systemd systemd-sysv dbus ca-certificates curl iproute2 iputils-ping wireguard-tools && \
    apt-get clean && rm -rf /var/lib/apt/lists/* && \
    systemctl mask getty.target console-getty.service systemd-logind.service systemd-udevd.service systemd-firstboot.service && \
    rm -f /etc/machine-id /var/lib/dbus/machine-id && touch /etc/machine-id
# The lab registry serves the images built from this repository over plain
# HTTP. The installer merges its own setting into this file.
COPY daemon.json /etc/docker/daemon.json
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
