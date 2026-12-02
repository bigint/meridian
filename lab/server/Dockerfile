# A "server": sshd plus its own Docker daemon, for Kamal or Kaji to deploy to.
FROM docker:29-dind
RUN apk add --no-cache --upgrade openssh openssh-client-common bash curl && (passwd -u root 2>/dev/null || sed -i 's/^root:!/root:*/' /etc/shadow 2>/dev/null || true)
# Kaji reaches Docker by forwarding the engine socket over SSH, which
# Alpine's sshd turns off by default.
RUN mkdir -p /etc/ssh/sshd_config.d && echo 'AllowTcpForwarding yes' > /etc/ssh/sshd_config.d/forwarding.conf
COPY entrypoint.sh /usr/local/bin/lab-server
ENTRYPOINT ["/usr/local/bin/lab-server"]
